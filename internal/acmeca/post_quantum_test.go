package acmeca

import (
	"crypto/x509"
	"encoding/base64"
	"net"
	"testing"

	"simpleca/internal/acme"
	"simpleca/internal/ca"
	"simpleca/internal/csr"
	"simpleca/internal/key"
)

func TestPostQuantumACMEIssuance(t *testing.T) {
	caKey, err := key.GenerateMLDSAKey()
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := ca.GenerateCACert("Test CA", "", "", "", "", "", "", "", caKey, 365)
	if err != nil {
		t.Fatal(err)
	}
	leafKey, err := key.GenerateMLDSAKey()
	if err != nil {
		t.Fatal(err)
	}
	request, err := csr.GenerateCSR("server.example", "", "", "", "", "", "", "", nil, []net.IP{net.ParseIP("127.0.0.1")}, leafKey)
	if err != nil {
		t.Fatal(err)
	}

	oldKey, oldCert, oldMode := CaKey, CaCert, postQuantum
	defer func() { CaKey, CaCert, postQuantum = oldKey, oldCert, oldMode }()
	CaKey, CaCert, postQuantum = caKey, caCert, true

	der, err := createCrt(&acme.CSRMessage{Csr: base64.RawURLEncoding.EncodeToString(request.Raw)})
	if err != nil {
		t.Fatal(err)
	}
	issued, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	if err := issued.CheckSignatureFrom(caCert); err != nil {
		t.Fatalf("ACME-issued certificate signature did not verify: %v", err)
	}
	if !key.IsPostQuantum(issued.PublicKey) || issued.SignatureAlgorithm != x509.MLDSA65 {
		t.Fatalf("issued algorithms = %v / %v, want ML-DSA-65", issued.PublicKeyAlgorithm, issued.SignatureAlgorithm)
	}
}
