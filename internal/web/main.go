package web

import (
	"context"
	"crypto/x509"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"simpleca/flags"
	"simpleca/internal/ca"
	"simpleca/internal/cert"
	"simpleca/internal/key"
	"simpleca/tools"
	"strings"
	"syscall"
	"time"
)

var (
	f = flags.NewFlag("simpleca")
)

func usage() {
	fmt.Print(`
Usage:  simpleca web COMMAND

Start an automatic certificate authority web server

Options:
`)
	f.PrintDefaults()
	os.Exit(1)
}

// caValidityDays is the lifetime of a CA certificate created at startup.
const caValidityDays = 3650

var (
	CaKey     any               = nil
	CaCert    *x509.Certificate = nil
	CaCertURL string            = ""
)

type TKey struct {
	Priv string `json:"priv,omitempty"`
	Pub  string `json:"pub,omitempty"`
}

type TCa struct {
	Key string `json:"key,omitempty"`
	Crt string `json:"crt,omitempty"`
}

type Resp struct {
	Csr string `json:"csr,omitempty"`
	Crt string `json:"crt,omitempty"`
	Key *TKey  `json:"key,omitempty"`
	Ca  *TCa   `json:"ca,omitempty"`
}

func Main(args []string) {
	dir := f.String("dir", "", "Root directory of static files (none served if empty; must not contain private keys)")
	port := f.String("port", ":80", "Port server")

	caKeyFile := f.String("ca-key", "ca.key", "Private key of the certificates authority")
	caPassphrase := f.String("ca-pass", "", "Private key passphrase of the certificates authority")
	caCertFile := f.String("ca-cert", "ca.crt", "Certificate of the certificates authority")
	caCertURL := f.String("issuer-cert-url", "", "URL of the certificates authority's certificate")

	ssl := f.Bool("ssl", false, "Enable SSL server mode")
	keyFile := f.String("key", "", "Private key of the certificates authority web server")
	certFile := f.String("cert", "", "Certificate of the certificates authority web server")

	c := f.String("C", ConfigC, "Default Country name")
	st := f.String("ST", ConfigST, "Default State")
	l := f.String("L", ConfigL, "Default Locality")
	o := f.String("O", ConfigO, "Default Organization")
	ou := f.String("OU", ConfigOU, "Default Unit")
	nbDays := f.Int("nbdays", ConfigDays, "Default certificate number of days expiration")
	size := f.Int("size", ConfigSize, "Default private key size")
	postQuantum := f.Bool("post-quantum", false, "Use ML-DSA-65 for the certificate authority")

	f.SetUsage(usage)
	f.ParseArgs(args[1:])

	ConfigC = *c
	ConfigST = *st
	ConfigL = *l
	ConfigO = *o
	ConfigOU = *ou
	ConfigDays = *nbDays
	ConfigSize = *size
	ConfigPostQuantum = *postQuantum

	if ConfigDays < 1 || ConfigDays > ca.MaxCertDays {
		fmt.Fprintf(os.Stderr, "nbdays must be between 1 and %d\n", ca.MaxCertDays)
		os.Exit(1)
	}
	if ConfigSize < key.MinRSABits {
		fmt.Fprintf(os.Stderr, "size must be at least %d\n", key.MinRSABits)
		os.Exit(1)
	}
	if ConfigSize > maxKeySize {
		maxKeySize = ConfigSize
	}

	if len(*dir) > 0 {
		for _, file := range []string{*caKeyFile, *keyFile} {
			if len(file) == 0 {
				continue
			}
			inside, err := insideDir(file, *dir)
			if err != nil {
				fmt.Fprintln(os.Stderr, "Can not check location of private key:", err)
				os.Exit(1)
			}
			if inside {
				fmt.Fprintf(os.Stderr, "Refusing to start: private key %s is inside the served directory %s\n", file, *dir)
				os.Exit(1)
			}
		}
	}

	var err error

	if b, _ := tools.Exists(*caKeyFile); !b {
		fmt.Fprintln(os.Stderr, "Certificate authority private key does not exist, creating", *caKeyFile)
		if err := ca.GenerateCAPrivateKeyFileWithPostQuantum(*caKeyFile, *caPassphrase, *size, *postQuantum); err != nil {
			fmt.Fprintln(os.Stderr, "Can not create CA private key file")
			os.Exit(1)
		}
	}
	CaKey, err = key.LoadPrivateKeyFile(*caKeyFile, *caPassphrase)
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		os.Exit(1)
	}
	if *postQuantum && !key.IsPostQuantum(CaKey) {
		fmt.Fprintln(os.Stderr, "--post-quantum requires an ML-DSA CA private key")
		os.Exit(1)
	}

	if b, _ := tools.Exists(*caCertFile); !b {
		fmt.Fprintln(os.Stderr, "Certificate authority certificate does not exist, creating", *caCertFile)
		if err := ca.GenerateCACertFile("EasyCA", *c, *st, *l, *o, *ou, "", "", CaKey, caValidityDays, *caCertFile); err != nil {
			fmt.Fprintln(os.Stderr, "Can not create CA certificate file")
			os.Exit(1)
		}
	}
	CaCert, err = cert.LoadCertFile(*caCertFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		os.Exit(1)
	}
	if *postQuantum && !key.IsPostQuantum(CaCert.PublicKey) {
		fmt.Fprintln(os.Stderr, "--post-quantum requires an ML-DSA CA certificate")
		os.Exit(1)
	}

	if len(*caCertURL) > 0 {
		CaCertURL = *caCertURL
	}

	if *ssl {
		if len(*keyFile) == 0 {
			*keyFile = *caKeyFile
		} else if b, _ := tools.Exists(*keyFile); !b {
			fmt.Fprintln(os.Stderr, "Certificate authority web server private key does not exist")
			os.Exit(1)
		}
		if len(*certFile) == 0 {
			*certFile = *caCertFile
		} else if b, _ := tools.Exists(*certFile); !b {
			fmt.Fprintln(os.Stderr, "Certificate authority web server certificate does not exist")
			os.Exit(1)
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/alive", alive)
	mux.Handle("/key/pub", Logs(http.HandlerFunc(Pub)))
	mux.Handle("/key", Logs(http.HandlerFunc(Key)))
	mux.Handle("/csr", Logs(http.HandlerFunc(Csr)))
	mux.Handle("/crt", Logs(http.HandlerFunc(Crt)))
	mux.Handle("/sign", Logs(http.HandlerFunc(Sign)))
	mux.Handle("/ca/ca.crt", Logs(http.HandlerFunc(CaCaCrt)))

	if len(*dir) > 0 {
		mux.Handle("/", Logs(http.FileServer(http.Dir(*dir))))
	}

	if !strings.Contains(*port, ":") {
		*port = ":" + *port
	}
	fmt.Println("Starting web server on port " + *port + " ...")

	var server = tools.NewHTTPServer(*port, mux, maxBodyBytes)

	go func() {
		if *ssl {
			err = server.ListenAndServeTLS(*certFile, *keyFile)
		} else {
			err = server.ListenAndServe()
		}
		if err != nil {
			if err != http.ErrServerClosed {
				fmt.Fprintln(os.Stderr, "Can not start CA web server", err)
				os.Exit(1)
			}
		}
	}()

	quit := make(chan os.Signal)
	signal.Notify(quit, syscall.SIGQUIT, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if server != nil {
		if err := server.Shutdown(ctx); err != nil {
			log.Fatal("Server forced to shutdown:", err)
		}
	}
	log.Println("Server exiting")
}

func alive(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	fmt.Fprintf(w, "alive")
}

func GetParam(r *http.Request, name, def string) string {
	t := r.URL.Query().Get(name)
	if len(t) == 0 {
		t = def
	}
	return t
}
