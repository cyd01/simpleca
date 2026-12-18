package web

import (
	"crypto"
	"encoding/json"
	"encoding/pem"
	"net"
	"net/http"
	"simpleca/internal/csr"
	"simpleca/internal/key"
	"simpleca/tools"
	"strings"
)

func Csr(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	r.ParseForm()
	body, ok := readBody(w, r)
	if !ok {
		return
	}
	if !acquireKeyWork(w) {
		return
	}
	defer releaseKeyWork()

	passphrase := GetParam(r, "passphrase", "")
	C := GetParam(r, "C", ConfigC)
	ST := GetParam(r, "ST", ConfigST)
	L := GetParam(r, "L", ConfigL)
	O := GetParam(r, "O", ConfigO)
	OU := GetParam(r, "OU", ConfigOU)
	name := GetParam(r, "CN", "")
	postQuantum, ok := requestedPostQuantum(w, r)
	if !ok {
		return
	}
	SA := ""
	PC := ""
	if len(name) == 0 {
		http.Error(w, "Common name can not be empty", http.StatusBadRequest)
		return
	}
	altNames := strings.Split(GetParam(r, "altnames", name), ",")
	ipss := GetParam(r, "ips", "")
	var ips []net.IP = []net.IP{}
	if len(ipss) > 0 {
		for _, i := range strings.Split(ipss, ",") {
			ips = append(ips, net.ParseIP(strings.TrimSpace(i)))
		}
	} else {
		ips = []net.IP{net.ParseIP(strings.TrimSpace("127.0.0.1"))}
	}

	kkey, err := key.LoadPrivateKey(body, passphrase)
	if err != nil {
		http.Error(w, "Unable to convert to private key: "+err.Error(), http.StatusBadRequest)
		return
	}
	privateKey, ok := kkey.(crypto.Signer)
	if !ok {
		http.Error(w, "Wrong key type", http.StatusBadRequest)
		return
	}
	if postQuantum && !key.IsPostQuantum(privateKey) {
		http.Error(w, "post-quantum mode requires an ML-DSA private key", http.StatusBadRequest)
		return
	}
	ccsr, err := csr.GenerateCSR(name, C, ST, L, O, OU, SA, PC, altNames, ips, privateKey)
	if err != nil {
		http.Error(w, "Error while generating certificate signing request: "+err.Error(), http.StatusInternalServerError)
		return
	}
	csrBlock := csr.ConvertCSRToBlock(ccsr)
	csrBytes := pem.EncodeToMemory(csrBlock)
	if tools.Contains(r.Header["Accept"], "application/json") {
		w.Header().Add("Content-type", "application/json")
		r := Resp{Csr: string(csrBytes)}
		resp, _ := json.Marshal(r)
		w.WriteHeader(http.StatusOK)
		w.Write(resp)
	} else {
		w.Header().Add("Content-type", "text/plain")
		w.WriteHeader(http.StatusOK)
		w.Write(csrBytes)
	}
}
