package remote

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	// lanLife is the whole validity of the LAN certificate; iOS refuses a leaf over 825 days under a root the user added.
	lanLife = 824 * 24 * time.Hour
	// lanBackdate is how far before now it starts, for a phone whose clock is behind.
	lanBackdate = time.Hour
	serialBits  = 127

	lanKeyFile  = "leaf.key"
	lanLeafFile = "leaf.pem"
	// LANCAFile is the CA certificate as DER, the form iOS opens as a profile.
	LANCAFile = "ca.cer"

	pemKey  = "PRIVATE KEY"
	pemCert = "CERTIFICATE"
)

var (
	// ErrNoLANCert says no LAN certificate is made.
	ErrNoLANCert = errors.New("no LAN certificate is made")
	errLANName   = errors.New("not a Bonjour name")
	errLANFiles  = errors.New("the LAN certificate's files do not fit each other")

	bonjourName = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.local$`)
)

// LANCert is the certificate of the Mac's Bonjour name: the CA the phone trusts as DER, and the leaf with its key.
type LANCert struct {
	Name           string
	Made, NotAfter time.Time
	CA             []byte
	TLS            tls.Certificate
}

func lanFiles() []string { return []string{lanKeyFile, lanLeafFile, LANCAFile} }

// LANMake makes a CA and one leaf for name, a label under .local, and writes the leaf, its key and the CA certificate into
// dir in place of the old ones. The CA key lives in this call only: no second leaf can be signed.
func LANMake(dir, name string, now time.Time) (*LANCert, error) {
	name = normal(name)
	if !bonjourName.MatchString(name) {
		return nil, fmt.Errorf("%w: %q", errLANName, name)
	}

	caDER, leafDER, key, err := signLAN(name, now)
	if err != nil {
		return nil, fmt.Errorf("make the LAN certificate: %w", err)
	}

	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("make the LAN certificate: %w", err)
	}

	if rerr := LANRemove(dir); rerr != nil {
		return nil, rerr
	}

	if err = os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("write the LAN certificate: %w", err)
	}

	for _, f := range []struct {
		name string
		data []byte
	}{
		{lanKeyFile, pem.EncodeToMemory(&pem.Block{Type: pemKey, Bytes: keyDER})},
		{lanLeafFile, pem.EncodeToMemory(&pem.Block{Type: pemCert, Bytes: leafDER})},
		{LANCAFile, caDER},
	} {
		if err = os.WriteFile(filepath.Join(dir, f.name), f.data, 0o600); err != nil {
			return nil, fmt.Errorf("write the LAN certificate: %w", err)
		}
	}

	return LANRead(dir)
}

// signLAN answers the CA's and the leaf's DER and the leaf's key.
func signLAN(name string, now time.Time) (caDER, leafDER []byte, key *ecdsa.PrivateKey, err error) {
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("CA key: %w", err)
	}

	if key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
		return nil, nil, nil, fmt.Errorf("leaf key: %w", err)
	}

	caSerial, err := serial()
	if err != nil {
		return nil, nil, nil, err
	}

	leafSerial, err := serial()
	if err != nil {
		return nil, nil, nil, err
	}

	start := now.Add(-lanBackdate).Truncate(time.Second)
	end := start.Add(lanLife)

	ca := &x509.Certificate{
		SerialNumber: caSerial, Subject: pkix.Name{CommonName: "patrol CA for " + name},
		NotBefore: start, NotAfter: end,
		KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true, IsCA: true, MaxPathLenZero: true,
		PermittedDNSDomains: []string{name},
	}

	caDER, err = x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("CA: %w", err)
	}

	if ca, err = x509.ParseCertificate(caDER); err != nil {
		return nil, nil, nil, fmt.Errorf("CA: %w", err)
	}

	leaf := &x509.Certificate{
		SerialNumber: leafSerial, Subject: pkix.Name{CommonName: name},
		NotBefore: start, NotAfter: end,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true, DNSNames: []string{name},
	}

	leafDER, err = x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, caKey)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("leaf: %w", err)
	}

	return caDER, leafDER, key, nil
}

func serial() (*big.Int, error) {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), serialBits))
	if err != nil {
		return nil, fmt.Errorf("serial: %w", err)
	}

	return n.Add(n, big.NewInt(1)), nil
}

// LANRead reads the certificate LANMake wrote into dir: ErrNoLANCert when dir holds none of its files, another error when
// one is missing or of another certificate.
func LANRead(dir string) (*LANCert, error) {
	data := map[string][]byte{}

	var missing []string

	for _, name := range lanFiles() {
		b, err := os.ReadFile(filepath.Join(dir, name))

		switch {
		case errors.Is(err, fs.ErrNotExist):
			missing = append(missing, name)
		case err != nil:
			return nil, fmt.Errorf("read the LAN certificate: %w", err)
		default:
			data[name] = b
		}
	}

	switch len(missing) {
	case 0:
	case len(lanFiles()):
		return nil, ErrNoLANCert
	default:
		return nil, fmt.Errorf("%w: no %s", errLANFiles, strings.Join(missing, ", "))
	}

	pair, err := tls.X509KeyPair(data[lanLeafFile], data[lanKeyFile])
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errLANFiles, err)
	}

	ca, err := x509.ParseCertificate(data[LANCAFile])
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errLANFiles, err)
	}

	if err = pair.Leaf.CheckSignatureFrom(ca); err != nil {
		return nil, fmt.Errorf("%w: %w", errLANFiles, err)
	}

	if len(pair.Leaf.DNSNames) != 1 {
		return nil, fmt.Errorf("%w: %d names", errLANFiles, len(pair.Leaf.DNSNames))
	}

	return &LANCert{Name: pair.Leaf.DNSNames[0], Made: pair.Leaf.NotBefore.Add(lanBackdate), NotAfter: pair.Leaf.NotAfter,
		CA: ca.Raw, TLS: pair}, nil
}

// LANLeaf is the public certificate of dir, the one file LANName reads.
func LANLeaf(dir string) string { return filepath.Join(dir, lanLeafFile) }

// LANName is the one DNS name of the leaf of dir, read without its key: ErrNoLANCert when there is no leaf.
func LANName(dir string) (string, error) {
	data, err := os.ReadFile(LANLeaf(dir))

	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", ErrNoLANCert
	case err != nil:
		return "", fmt.Errorf("read the LAN certificate: %w", err)
	}

	block, _ := pem.Decode(data)
	if block == nil {
		return "", fmt.Errorf("%w: no certificate in %s", errLANFiles, lanLeafFile)
	}

	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", fmt.Errorf("%w: %w", errLANFiles, err)
	}

	if len(leaf.DNSNames) != 1 {
		return "", fmt.Errorf("%w: %d names", errLANFiles, len(leaf.DNSNames))
	}

	return leaf.DNSNames[0], nil
}

// LANRemove removes dir with the certificate and its key.
func LANRemove(dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("remove the LAN certificate: %w", err)
	}

	return nil
}
