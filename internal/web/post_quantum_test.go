package web

import (
	"bytes"
	"encoding/json"
	"encoding/pem"
	"net/http/httptest"
	"testing"

	"simpleca/internal/ca"
	"simpleca/internal/cert"
	"simpleca/internal/csr"
	"simpleca/internal/key"
)

func TestPostQuantumCRTEndpoint(t *testing.T) {
	caKey, err := key.GenerateMLDSAKey()
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := ca.GenerateCACert("Test CA", "", "", "", "", "", "", "", caKey, 365)
	if err != nil {
		t.Fatal(err)
	}

	oldKey, oldCert, oldURL, oldMode := CaKey, CaCert, CaCertURL, ConfigPostQuantum
	defer func() {
		CaKey, CaCert, CaCertURL, ConfigPostQuantum = oldKey, oldCert, oldURL, oldMode
	}()
	CaKey, CaCert, CaCertURL, ConfigPostQuantum = caKey, caCert, "", false

	request := httptest.NewRequest("GET", "/crt?CN=localhost&post-quantum=true", nil)
	request.Header.Set("Accept", "application/json")
	response := httptest.NewRecorder()
	Crt(response, request)
	if response.Code != 200 {
		t.Fatalf("status = %d, body: %s", response.Code, response.Body)
	}
	var result Resp
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	issued, err := cert.LoadCert([]byte(result.Crt))
	if err != nil {
		t.Fatal(err)
	}
	if !key.IsPostQuantum(issued.PublicKey) {
		t.Fatal("issued certificate does not contain an ML-DSA public key")
	}
	if err := issued.CheckSignatureFrom(caCert); err != nil {
		t.Fatalf("issued certificate signature did not verify: %v", err)
	}
}

func TestPostQuantumCSRHandlerAcceptsMLDSAKey(t *testing.T) {
	privateKey, err := key.GenerateMLDSAKey()
	if err != nil {
		t.Fatal(err)
	}
	block, err := key.ConvertMLDSAKeyToBlock(privateKey, "")
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(block)
	request := httptest.NewRequest("POST", "/csr?CN=localhost&post-quantum=true", bytes.NewReader(keyPEM))
	response := httptest.NewRecorder()
	Csr(response, request)
	if response.Code != 200 {
		t.Fatalf("status = %d, body: %s", response.Code, response.Body)
	}
	requestCSR, err := csr.LoadCSR(response.Body.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if !key.IsPostQuantum(requestCSR.PublicKey) {
		t.Fatal("CSR does not contain an ML-DSA public key")
	}
	if err := requestCSR.CheckSignature(); err != nil {
		t.Fatalf("CSR signature did not verify: %v", err)
	}
}
