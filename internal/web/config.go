package web

import (
	"net/http"
	"strconv"

	"simpleca/internal/ca"
)

var (
	ConfigC           string = "FR"
	ConfigST          string = "France"
	ConfigL           string = "Paris"
	ConfigO           string = "MyOrg"
	ConfigOU          string = "MyUnit"
	ConfigSize        int    = 2048
	ConfigDays        int    = ca.MaxCertDays
	ConfigKeyType     string = "rsa"
	ConfigPostQuantum bool
)

func requestedPostQuantum(w http.ResponseWriter, r *http.Request) (bool, bool) {
	values, present := r.URL.Query()["post-quantum"]
	if !present {
		return ConfigPostQuantum, true
	}
	if len(values) != 1 {
		http.Error(w, "post-quantum must be specified once", http.StatusBadRequest)
		return false, false
	}
	enabled, err := strconv.ParseBool(values[0])
	if err != nil {
		http.Error(w, "post-quantum must be a boolean", http.StatusBadRequest)
		return false, false
	}
	return enabled, true
}
