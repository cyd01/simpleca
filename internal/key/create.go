package key

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
)

func CreateUsage() {
	fmt.Println(`
Usage:  simpleca key create [OPTIONS]

Create a new private key

Options:`)
	f.PrintDefaults()
	os.Exit(0)
}

func Create(args []string) {

	size := f.Int("size", 2048, "Private key size (in bits")
	out := f.String("out", "-", "Output file (- for standard output)")
	passphrase := f.String("passphrase", "", "Private key passphrase")
	ktype := f.String("type", "rsa", "Private key type (rsa, ecdsa, or mldsa)")
	postQuantum := f.Bool("post-quantum", false, "Generate an ML-DSA-65 private key")

	f.SetUsage(CreateUsage)
	f.ParseArgs(args[1:])
	if f.NArg() != 0 {
		CreateUsage()
	} else {
		if *postQuantum {
			*ktype = "mldsa"
		}
		switch *ktype {
		case "rsa":
			if err := GenerateRSAKeyFile(*size, *passphrase, *out); err != nil {
				fmt.Fprint(os.Stderr, err.Error())
				os.Exit(1)
			}
		case "ecdsa":
			if err := GenerateECDSAKeyFile(*passphrase, *out); err != nil {
				fmt.Fprint(os.Stderr, err.Error())
				os.Exit(1)
			}
		case "mldsa":
			if err := GenerateMLDSAKeyFile(*passphrase, *out); err != nil {
				fmt.Fprint(os.Stderr, err.Error())
				os.Exit(1)
			}
		default:
			fmt.Fprintf(os.Stderr, "Unknown private key type")
			os.Exit(1)
		}
	}
}

// createKeyFile opens a private key file for writing, readable by its owner
// only, including when it replaces an existing file.
func createKeyFile(filename string) (*os.File, error) {
	file, err := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	if err := file.Chmod(0o600); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func GenerateRSAKey(size int) (*rsa.PrivateKey, error) {
	if size < MinRSABits {
		return nil, fmt.Errorf("RSA key size must be at least %d bits", MinRSABits)
	}
	if privatekey, err := rsa.GenerateKey(rand.Reader, size); err != nil {
		return nil, errors.New("Can not generate RSA private key")
	} else {
		return privatekey, nil
	}
}

func GenerateECDSAKey() (*ecdsa.PrivateKey, error) {
	if privatekey, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader); err != nil {
		return nil, errors.New("Can not generate ECDSA private key")
	} else {
		return privatekey, nil
	}
}

func GenerateMLDSAKey() (*mldsa.PrivateKey, error) {
	privateKey, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		return nil, fmt.Errorf("can not generate ML-DSA-65 private key: %w", err)
	}
	return privateKey, nil
}

func GenerateSigningKey(postQuantum bool, rsaSize int) (crypto.Signer, error) {
	if postQuantum {
		return GenerateMLDSAKey()
	}
	return GenerateRSAKey(rsaSize)
}

func WritePrivateKeyFile(privateKey crypto.Signer, passphrase, filename string) error {
	switch k := privateKey.(type) {
	case *rsa.PrivateKey:
		return WriteRSAKeyFile(k, passphrase, filename)
	case *ecdsa.PrivateKey:
		return WriteECDSAKeyFile(k, passphrase, filename)
	case *mldsa.PrivateKey:
		return WriteMLDSAKeyFile(k, passphrase, filename)
	default:
		return fmt.Errorf("unsupported private key type %T", privateKey)
	}
}

func ConvertPrivateKeyToBlock(privateKey crypto.Signer, passphrase string) (*pem.Block, error) {
	switch k := privateKey.(type) {
	case *rsa.PrivateKey:
		return ConvertRSAKeyToBlock(k, passphrase)
	case *ecdsa.PrivateKey:
		return ConvertECDSAKeyToBlock(k, passphrase)
	case *mldsa.PrivateKey:
		return ConvertMLDSAKeyToBlock(k, passphrase)
	default:
		return nil, fmt.Errorf("unsupported private key type %T", privateKey)
	}
}

func WriteRSAKeyStream(privatekey *rsa.PrivateKey, passphrase string, file *os.File) error {
	if privateKeyBlock, err := ConvertRSAKeyToBlock(privatekey, passphrase); err != nil {
		return err
	} else {
		err = pem.Encode(file, privateKeyBlock)
		if err != nil {
			return errors.New("Error when encode private key to : " + err.Error())
		}
		return nil
	}
}

func WriteECDSAKeyStream(privatekey *ecdsa.PrivateKey, passphrase string, file *os.File) error {
	if privateKeyBlock, err := ConvertECDSAKeyToBlock(privatekey, passphrase); err != nil {
		return err
	} else {
		err = pem.Encode(file, privateKeyBlock)
		if err != nil {
			return errors.New("Error when encode private key to pem: " + err.Error())
		}
		return nil
	}
}

func WriteRSAKeyFile(privatekey *rsa.PrivateKey, passphrase, filename string) error {
	var file *os.File
	var err error
	if filename == "-" {
		file = os.Stdout
	} else {
		file, err = createKeyFile(filename)
		if err != nil {
			return errors.New("Error when creating file")
		}
		defer file.Close()
	}
	return WriteRSAKeyStream(privatekey, passphrase, file)
}

func WriteECDSAKeyFile(privatekey *ecdsa.PrivateKey, passphrase, filename string) error {
	var file *os.File
	var err error
	if filename == "-" {
		file = os.Stdout
	} else {
		file, err = createKeyFile(filename)
		if err != nil {
			return errors.New("Error when creating file")
		}
		defer file.Close()
	}
	return WriteECDSAKeyStream(privatekey, passphrase, file)
}

func WriteMLDSAKeyFile(privatekey *mldsa.PrivateKey, passphrase, filename string) error {
	privateKeyBlock, err := ConvertMLDSAKeyToBlock(privatekey, passphrase)
	if err != nil {
		return err
	}
	var file *os.File
	if filename == "-" {
		file = os.Stdout
	} else {
		file, err = createKeyFile(filename)
		if err != nil {
			return errors.New("Error when creating file")
		}
		defer file.Close()
	}
	if err := pem.Encode(file, privateKeyBlock); err != nil {
		return fmt.Errorf("error when encoding ML-DSA private key: %w", err)
	}
	return nil
}

func ConvertRSAKeyToBlock(privatekey *rsa.PrivateKey, passphrase string) (*pem.Block, error) {
	if passphrase == "" {
		return &pem.Block{
			Type:  "RSA PRIVATE KEY",
			Bytes: x509.MarshalPKCS1PrivateKey(privatekey),
		}, nil
	}
	return encryptKey(privatekey, passphrase)
}

func ConvertECDSAKeyToBlock(privatekey *ecdsa.PrivateKey, passphrase string) (*pem.Block, error) {
	if passphrase != "" {
		return encryptKey(privatekey, passphrase)
	}
	privateKeyBytes, err := x509.MarshalECPrivateKey(privatekey)
	if err != nil {
		return nil, errors.New("Can not convert ECDSA to Block: " + err.Error())
	}
	return &pem.Block{
		Type:  "EC PRIVATE KEY",
		Bytes: privateKeyBytes,
	}, nil
}

func ConvertMLDSAKeyToBlock(privatekey *mldsa.PrivateKey, passphrase string) (*pem.Block, error) {
	if passphrase != "" {
		return encryptKey(privatekey, passphrase)
	}
	privateKeyBytes, err := x509.MarshalPKCS8PrivateKey(privatekey)
	if err != nil {
		return nil, fmt.Errorf("can not encode ML-DSA private key: %w", err)
	}
	return &pem.Block{Type: "PRIVATE KEY", Bytes: privateKeyBytes}, nil
}

func GenerateMLDSAKeyBlock(passphrase string) (*pem.Block, error) {
	privateKey, err := GenerateMLDSAKey()
	if err != nil {
		return nil, err
	}
	return ConvertMLDSAKeyToBlock(privateKey, passphrase)
}

func encryptKey(privatekey any, passphrase string) (*pem.Block, error) {
	der, err := x509.MarshalPKCS8PrivateKey(privatekey)
	if err != nil {
		return nil, errors.New("Unable to encode private key: " + err.Error())
	}
	block, err := encryptPKCS8(der, passphrase)
	if err != nil {
		return nil, errors.New("Unable to encrypt private key: " + err.Error())
	}
	return block, nil
}

func GenerateRSAKeyBlock(size int, passphrase string) (*pem.Block, error) {
	privatekey, err := GenerateRSAKey(size)
	if err != nil {
		return nil, err
	} else {
		if privateKeyBlock, err := ConvertRSAKeyToBlock(privatekey, passphrase); err != nil {
			return nil, err
		} else {
			return privateKeyBlock, nil
		}
	}
}

func GenerateECDSAKeyBlock(passphrase string) (*pem.Block, error) {
	privatekey, err := GenerateECDSAKey()
	if err != nil {
		return nil, err
	} else {
		if privateKeyBlock, err := ConvertECDSAKeyToBlock(privatekey, passphrase); err != nil {
			return nil, err
		} else {
			return privateKeyBlock, nil
		}
	}
}

func GenerateRSAKeyStream(size int, passphrase string, file *os.File) error {
	if privateKeyBlock, err := GenerateRSAKeyBlock(size, passphrase); err != nil {
		return err
	} else {
		err = pem.Encode(file, privateKeyBlock)
		if err != nil {
			return errors.New("Error when encode private pem: " + err.Error())
		}
		return nil
	}
}

func GenerateECDSAKeyStream(passphrase string, file *os.File) error {
	if privateKeyBlock, err := GenerateECDSAKeyBlock(passphrase); err != nil {
		return err
	} else {
		err = pem.Encode(file, privateKeyBlock)
		if err != nil {
			return errors.New("Error when encode private pem: " + err.Error())
		}
		return nil
	}
}

func GenerateRSAKeyFile(size int, passphrase string, filename string) error {
	var privatePem *os.File
	var err error
	if filename == "-" {
		privatePem = os.Stdout
	} else {
		privatePem, err = createKeyFile(filename)
		if err != nil {
			return errors.New("Error when creating file")
		}
		defer privatePem.Close()
	}
	return GenerateRSAKeyStream(size, passphrase, privatePem)
}

func GenerateECDSAKeyFile(passphrase string, filename string) error {
	var privatePem *os.File
	var err error
	if filename == "-" {
		privatePem = os.Stdout
	} else {
		privatePem, err = createKeyFile(filename)
		if err != nil {
			return errors.New("Error when creating file")
		}
		defer privatePem.Close()
	}
	return GenerateECDSAKeyStream(passphrase, privatePem)
}

func GenerateMLDSAKeyFile(passphrase, filename string) error {
	privateKey, err := GenerateMLDSAKey()
	if err != nil {
		return err
	}
	return WriteMLDSAKeyFile(privateKey, passphrase, filename)
}
