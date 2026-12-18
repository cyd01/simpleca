package web

import (
	"encoding/json"
	"encoding/pem"
	"net/http"
	"simpleca/internal/key"
	"simpleca/tools"
	"strconv"
	"strings"
)

func Key(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	r.ParseForm()
	var err error
	var size int = ConfigSize

	q := r.URL.Query()

	s := q.Get("size")
	if len(s) > 0 {
		if size, err = strconv.Atoi(s); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte("Wrong key size"))
			return
		}
	}
	if !checkKeySize(w, size) {
		return
	}
	passphrase := GetParam(r, "passphrase", "")
	t := strings.ToLower(GetParam(r, "type", ConfigKeyType))
	postQuantum, ok := requestedPostQuantum(w, r)
	if !ok {
		return
	}
	if postQuantum {
		t = "mldsa"
	}
	if !acquireKeyWork(w) {
		return
	}
	defer releaseKeyWork()

	w.Header().Add("Cache-control", "no-cache, no-store, must-revalidate")
	w.Header().Add("Expires", "0")
	switch t {
	case "rsa":
		if key, err := key.GenerateRSAKeyBlock(size, passphrase); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			w.Write([]byte("Error while generate private key"))
			return
		} else {
			bytes := pem.EncodeToMemory(key)
			if tools.Contains(r.Header["Accept"], "application/json") {
				w.Header().Add("Content-type", "application/json")
				r := Resp{}
				r.Key = new(TKey)
				r.Key.Priv = string(bytes)
				resp, _ := json.Marshal(r)
				w.WriteHeader(http.StatusOK)
				w.Write(resp)
			} else {
				w.Header().Add("Content-type", "text/plain")
				w.WriteHeader(http.StatusOK)
				w.Write(bytes)
			}
		}
		return
	case "ecdsa":
		if key, err := key.GenerateECDSAKeyBlock(passphrase); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			w.Write([]byte("Error while generate private key"))
			return
		} else {
			bytes := pem.EncodeToMemory(key)
			if tools.Contains(r.Header["Accept"], "application/json") {
				w.Header().Add("Content-type", "application/json")
				r := Resp{}
				r.Key = new(TKey)
				r.Key.Priv = string(bytes)
				resp, _ := json.Marshal(r)
				w.WriteHeader(http.StatusOK)
				w.Write(resp)
			} else {
				w.Header().Add("Content-type", "text/plain")
				w.WriteHeader(http.StatusOK)
				w.Write(bytes)
			}
		}
		return
	case "mldsa":
		if keyBlock, err := key.GenerateMLDSAKeyBlock(passphrase); err != nil {
			http.Error(w, "Error while generating ML-DSA private key: "+err.Error(), http.StatusInternalServerError)
			return
		} else {
			bytes := pem.EncodeToMemory(keyBlock)
			if tools.Contains(r.Header["Accept"], "application/json") {
				w.Header().Add("Content-type", "application/json")
				r := Resp{Key: &TKey{Priv: string(bytes)}}
				resp, _ := json.Marshal(r)
				w.WriteHeader(http.StatusOK)
				w.Write(resp)
			} else {
				w.Header().Add("Content-type", "text/plain")
				w.WriteHeader(http.StatusOK)
				w.Write(bytes)
			}
		}
		return
	default:
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte("Wrong key type"))
		return
	}
}
