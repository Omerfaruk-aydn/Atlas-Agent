package secops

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
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// certAuthority is the per-workspace local CA used by the recording proxy to
// intercept TLS for authorized hosts. The CA key stays in
// .atlas/security/ca with mode 0600 and is never sent anywhere.
type certAuthority struct {
	cert    *x509.Certificate
	key     *ecdsa.PrivateKey
	certPEM []byte
	path    string

	mu     sync.Mutex
	leaves map[string]*tls.Certificate
}

var caFileMu sync.Mutex

func caDir(root string) string {
	return filepath.Join(StateDirFor(root), "ca")
}

// loadOrCreateCA loads the workspace CA or creates a new ECDSA P-256 CA.
func loadOrCreateCA(root string) (*certAuthority, error) {
	caFileMu.Lock()
	defer caFileMu.Unlock()
	dir := caDir(root)
	certPath := filepath.Join(dir, "atlas-ca.crt")
	keyPath := filepath.Join(dir, "atlas-ca.key")
	if certPEM, certErr := os.ReadFile(certPath); certErr == nil {
		if keyPEM, keyErr := os.ReadFile(keyPath); keyErr == nil {
			if authority, parseErr := parseCA(certPEM, keyPEM, certPath); parseErr == nil && time.Until(authority.cert.NotAfter) > 24*time.Hour {
				return authority, nil
			}
		}
	}
	certPEM, keyPEM, err := generateCA()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("creating CA directory: %w", err)
	}
	if err := writeFileAtomic(keyPath, keyPEM); err != nil {
		return nil, fmt.Errorf("writing CA key: %w", err)
	}
	_ = os.Chmod(keyPath, 0o600)
	if err := writeFileAtomic(certPath, certPEM); err != nil {
		return nil, fmt.Errorf("writing CA certificate: %w", err)
	}
	authority, err := parseCA(certPEM, keyPEM, certPath)
	if err != nil {
		return nil, err
	}
	return authority, nil
}

func parseCA(certPEM, keyPEM []byte, certPath string) (*certAuthority, error) {
	certBlock, _ := pem.Decode(certPEM)
	if certBlock == nil || certBlock.Type != "CERTIFICATE" {
		return nil, errors.New("invalid CA certificate PEM")
	}
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		return nil, err
	}
	keyBlock, _ := pem.Decode(keyPEM)
	if keyBlock == nil {
		return nil, errors.New("invalid CA key PEM")
	}
	key, err := x509.ParseECPrivateKey(keyBlock.Bytes)
	if err != nil {
		return nil, err
	}
	if !cert.IsCA {
		return nil, errors.New("CA certificate is not a CA")
	}
	return &certAuthority{cert: cert, key: key, certPEM: certPEM, path: certPath, leaves: map[string]*tls.Certificate{}}, nil
}

func generateCA() (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("generating CA key: %w", err)
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, nil, err
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "Atlas Security Local Proxy CA",
			Organization: []string{"Atlas Security"},
		},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(5, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, nil, fmt.Errorf("creating CA certificate: %w", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return certPEM, keyPEM, nil
}

func randomSerial() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return nil, fmt.Errorf("generating certificate serial: %w", err)
	}
	return serial, nil
}

// leafFor returns a cached TLS certificate for host, signing one with the
// workspace CA when needed.
func (ca *certAuthority) leafFor(host string) (*tls.Certificate, error) {
	host = normalizeCertHost(host)
	ca.mu.Lock()
	defer ca.mu.Unlock()
	if cert, ok := ca.leaves[host]; ok {
		return cert, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: host, Organization: []string{"Atlas Security"}},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(30 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if ip := net.ParseIP(host); ip != nil {
		template.IPAddresses = []net.IP{ip}
	} else {
		template.DNSNames = []string{host}
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	leaf, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, err
	}
	ca.leaves[host] = &leaf
	if len(ca.leaves) > 256 {
		// Bound the cache; rarely reached in a single run.
		for name := range ca.leaves {
			if name != host {
				delete(ca.leaves, name)
				break
			}
		}
	}
	return &leaf, nil
}

func normalizeCertHost(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return host
}
