package ca

import (
	"crypto/rand"
	"crypto/x509"
	"fmt"
	"math/big"
	"os"
	"simpleca/internal/cert"
	"simpleca/internal/csr"
	"simpleca/internal/key"
	"simpleca/tools"
	"time"
)

func SignUsage() {
	fmt.Println(`
Usage:  simpleca ca sign [OPTIONS] FILENAME

Sign a certificate signing request

Options:`)
	f.PrintDefaults()
	os.Exit(0)
}

func Sign(args []string) {

	caKeyFile := f.String("ca-key", "ca.key", "Private key of the certificates authority")
	caPassphrase := f.String("ca-pass", "", "Private key passphrase of the certificates authority")
	caCertFile := f.String("ca-cert", "ca.crt", "Certificate of the certificates authority")
	caCertURL := f.String("issuer-cert-url", "", "URL of the certificates authority's certificate")
	postQuantum := f.Bool("post-quantum", false, "Require ML-DSA CA and CSR keys")

	days := f.Int("days", MaxCertDays, "Not valid after days")
	out := f.StringP("out", "c", "-", "Output file (- for standard output)")

	f.SetUsage(SignUsage)
	f.ParseArgs(args[1:])
	if f.NArg() != 1 {
		SignUsage()
	} else {
		filename := f.Arg(0)

		if filename != "-" {
			if b, _ := tools.Exists(filename); !b {
				fmt.Fprintln(os.Stderr, "Certificate signing request file does not exist")
				os.Exit(1)
			}
		}
		if b, _ := tools.Exists(*caKeyFile); !b {
			fmt.Fprintln(os.Stderr, "Certificate authority private key does not exist")
			os.Exit(1)
		}
		if b, _ := tools.Exists(*caCertFile); !b {
			fmt.Fprintln(os.Stderr, "Certificate authority certificate does not exist")
			os.Exit(1)
		}

		caKey, err := key.LoadPrivateKeyFile(*caKeyFile, *caPassphrase)
		if err != nil {
			fmt.Fprintln(os.Stderr, err.Error())
			os.Exit(1)
		}
		caCert, err := cert.LoadCertFile(*caCertFile)
		if err != nil {
			fmt.Fprintln(os.Stderr, err.Error())
			os.Exit(1)
		}
		csr, err := csr.LoadCSRFile(filename)
		if err != nil {
			fmt.Fprintln(os.Stderr, err.Error())
			os.Exit(1)
		}

		if *postQuantum && (!key.IsPostQuantum(caKey) || !key.IsPostQuantum(caCert.PublicKey)) {
			fmt.Fprintln(os.Stderr, "--post-quantum requires an ML-DSA CA key and certificate")
			os.Exit(1)
		}
		crt, err := CASignWithPolicy(csr, *days, caCert, caKey, *caCertURL, *postQuantum)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Unable to sign certificate "+err.Error())
			os.Exit(1)
		}

		fmt.Fprintln(os.Stderr, "Generating certificate")
		cert.WriteCertFile(crt, *out)
	}
}

// MaxCertDays is the longest validity, about three years, of a certificate
// issued by the CA.
const MaxCertDays = 1095

// Sign CSR with CA
func CASign(csr *x509.CertificateRequest, days int, ca *x509.Certificate, caPrivKey any, caCertURL string) (*x509.Certificate, error) {
	return CASignWithPolicy(csr, days, ca, caPrivKey, caCertURL, false)
}

func CASignWithPolicy(csr *x509.CertificateRequest, days int, ca *x509.Certificate, caPrivKey any, caCertURL string, postQuantum bool) (*x509.Certificate, error) {
	var err error
	if days < 1 || days > MaxCertDays {
		return nil, fmt.Errorf("validity must be between 1 and %d days", MaxCertDays)
	}
	if postQuantum && (!key.IsPostQuantum(caPrivKey) || !key.IsPostQuantum(ca.PublicKey) || !key.IsPostQuantum(csr.PublicKey)) {
		return nil, fmt.Errorf("post-quantum mode requires ML-DSA CA and CSR keys")
	}
	// Checked first so that an oversized key can not make verification expensive.
	if err = key.CheckPublicKeyStrength(csr.PublicKey); err != nil {
		return nil, err
	}

	if err = csr.CheckSignature(); err != nil {
		return nil, err
	}
	serialNumberLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serialNumber, err := rand.Int(rand.Reader, serialNumberLimit)
	if err != nil {
		return nil, err
	}
	certTemplate := x509.Certificate{
		// SignatureAlgorithm is left unset on purpose: it is chosen from the CA
		// key, never from the algorithm the requester used to sign the CSR.
		SerialNumber:   serialNumber,
		Subject:        csr.Subject,
		NotBefore:      time.Now(),
		NotAfter:       time.Now().AddDate(0, 0, days),
		KeyUsage:       x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:    []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		PublicKey:      csr.PublicKey,
		DNSNames:       csr.DNSNames,
		EmailAddresses: csr.EmailAddresses,
		IPAddresses:    csr.IPAddresses,
		URIs:           csr.URIs,
	}
	if key.IsPostQuantum(csr.PublicKey) {
		certTemplate.KeyUsage = x509.KeyUsageDigitalSignature
	}
	if len(caCertURL) > 0 {
		certTemplate.IssuingCertificateURL = []string{caCertURL}
	}
	//certTemplate.PublicKeyAlgorithm = csr.PublicKeyAlgorithm
	crtBytes, err := x509.CreateCertificate(rand.Reader, &certTemplate, ca, csr.PublicKey, caPrivKey)
	if err != nil {
		return nil, err
	}
	return x509.ParseCertificate(crtBytes)
}
