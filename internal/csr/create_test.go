package csr

import (
	"crypto/x509"
	"testing"

	"simpleca/internal/key"
)

func TestGenerateCSRUsesCompatibleSignatureAlgorithm(t *testing.T) {
	rsaKey, err := key.GenerateRSAKey(2048)
	if err != nil {
		t.Fatal(err)
	}
	ecdsaKey, err := key.GenerateECDSAKey()
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name       string
		privateKey any
		algorithm  x509.SignatureAlgorithm
	}{
		{name: "RSA", privateKey: rsaKey, algorithm: x509.SHA256WithRSA},
		{name: "ECDSA", privateKey: ecdsaKey, algorithm: x509.ECDSAWithSHA384},
	} {
		t.Run(test.name, func(t *testing.T) {
			request, err := GenerateCSR("example.com", "", "", "", "", "", "", "", nil, nil, test.privateKey)
			if err != nil {
				t.Fatal(err)
			}
			if request.SignatureAlgorithm != test.algorithm {
				t.Fatalf("signature algorithm = %v, want %v", request.SignatureAlgorithm, test.algorithm)
			}
			if err := request.CheckSignature(); err != nil {
				t.Fatalf("CSR signature did not verify: %v", err)
			}
		})
	}
}
