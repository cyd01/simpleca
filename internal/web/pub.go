package web

import (
	"encoding/json"
	"encoding/pem"
	"net/http"
	"simpleca/internal/key"
	"simpleca/tools"
)

func Pub(w http.ResponseWriter, r *http.Request) {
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

	if kkey, err := key.LoadPrivateKey(body, passphrase); err != nil {
		http.Error(w, "Unable to convert to private key: "+err.Error(), http.StatusBadRequest)
	} else {
		publicKeyBlock, err := key.GetPublicKey(kkey)
		if err != nil {
			http.Error(w, "Unable to convert to public key: "+err.Error(), http.StatusInternalServerError)
			return
		}
		bytes := pem.EncodeToMemory(publicKeyBlock)
		if tools.Contains(r.Header["Accept"], "application/json") {
			w.Header().Add("Content-type", "application/json")
			resp, _ := json.Marshal(Resp{Key: &TKey{Pub: string(bytes)}})
			w.WriteHeader(http.StatusOK)
			w.Write(resp)
		} else {
			w.Header().Add("Content-type", "text/plain")
			w.WriteHeader(http.StatusOK)
			w.Write(bytes)
		}
	}
}
