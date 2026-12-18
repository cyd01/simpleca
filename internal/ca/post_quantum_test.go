package ca

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"net"
	"testing"

	"simpleca/internal/csr"
	"simpleca/internal/key"
)

func TestPostQuantumCAIssuesMLDSACertificate(t *testing.T) {
	caKey, err := key.GenerateMLDSAKey()
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := GenerateCACert("Test CA", "", "", "", "", "", "", "", caKey, 365)
	if err != nil {
		t.Fatal(err)
	}
	if caCert.SignatureAlgorithm != x509.MLDSA65 {
		t.Fatalf("CA signature algorithm = %v, want ML-DSA-65", caCert.SignatureAlgorithm)
	}
	if err := caCert.CheckSignatureFrom(caCert); err != nil {
		t.Fatalf("CA self-signature did not verify: %v", err)
	}

	leafKey, err := key.GenerateMLDSAKey()
	if err != nil {
		t.Fatal(err)
	}
	request, err := csr.GenerateCSR("server.example", "", "", "", "", "", "", "", nil, []net.IP{net.ParseIP("127.0.0.1")}, leafKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := request.CheckSignature(); err != nil {
		t.Fatalf("CSR signature did not verify: %v", err)
	}
	issued, err := CASignWithPolicy(request, 30, caCert, caKey, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if !key.IsPostQuantum(issued.PublicKey) || issued.SignatureAlgorithm != x509.MLDSA65 {
		t.Fatalf("issued certificate algorithms = %v / %v, want ML-DSA", issued.PublicKeyAlgorithm, issued.SignatureAlgorithm)
	}
	if err := issued.CheckSignatureFrom(caCert); err != nil {
		t.Fatalf("issued certificate signature did not verify: %v", err)
	}

	classicalKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	classicalRequest, err := csr.GenerateCSR("classical.example", "", "", "", "", "", "", "", nil, nil, classicalKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CASignWithPolicy(classicalRequest, 30, caCert, caKey, "", true); err == nil {
		t.Fatal("post-quantum policy accepted a classical CSR key")
	}
}
