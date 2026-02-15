// Certificate store backed by SQLite.
// Vendored and adapted from git.sr.ht/~adnano/go-gemini/certificate.
package main

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"math/big"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// CertStore is a TLS certificate store backed by SQLite.
type CertStore struct {
	scopes map[string]struct{}
	certs  map[string]tls.Certificate
	mu     sync.RWMutex
}

// Register registers a scope (hostname or wildcard like "*.example.com").
func (s *CertStore) Register(scope string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scopes == nil {
		s.scopes = make(map[string]struct{})
	}
	s.scopes[scope] = struct{}{}
}

// Add stores a certificate for the given scope in memory and in the database.
func (s *CertStore) Add(scope string, cert tls.Certificate) error {
	if cert.Leaf == nil {
		parsed, err := x509.ParseCertificate(cert.Certificate[0])
		if err != nil {
			return err
		}
		cert.Leaf = parsed
	}

	if err := s.writeToDB(scope, cert); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.certs == nil {
		s.certs = make(map[string]tls.Certificate)
	}
	s.certs[scope] = cert
	return nil
}

// Get retrieves a certificate for the given hostname.
// Generates new certificates as needed and rotates expired ones.
func (s *CertStore) Get(hostname string) (*tls.Certificate, error) {
	s.mu.RLock()
	_, ok := s.scopes[hostname]
	if !ok {
		wildcard := strings.SplitN(hostname, ".", 2)
		if len(wildcard) == 2 {
			hostname = "*." + wildcard[1]
			_, ok = s.scopes[hostname]
		}
	}
	if !ok {
		_, ok = s.scopes["*"]
	}
	if !ok {
		s.mu.RUnlock()
		return nil, errors.New("unrecognized scope")
	}
	cert := s.certs[hostname]
	s.mu.RUnlock()

	if cert.Leaf == nil || cert.Leaf.NotAfter.Before(time.Now()) {
		newCert, err := createCert(hostname)
		if err != nil {
			return nil, err
		}
		if err := s.Add(hostname, newCert); err != nil {
			return nil, fmt.Errorf("failed to add certificate for %s: %w", hostname, err)
		}
		cert = newCert
	}

	return &cert, nil
}

// Load loads all certificates from the database into memory.
func (s *CertStore) Load() error {
	rows, err := DB.Query("SELECT scope, cert_data, private_key_data FROM certificates")
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var scope string
		var certData, keyData []byte
		if err := rows.Scan(&scope, &certData, &keyData); err != nil {
			return err
		}
		cert, err := tls.X509KeyPair(certData, keyData)
		if err != nil {
			continue
		}
		if cert.Leaf == nil {
			parsed, err := x509.ParseCertificate(cert.Certificate[0])
			if err != nil {
				continue
			}
			cert.Leaf = parsed
		}
		s.mu.Lock()
		if s.certs == nil {
			s.certs = make(map[string]tls.Certificate)
		}
		s.certs[scope] = cert
		s.mu.Unlock()
	}
	return nil
}

func (s *CertStore) writeToDB(scope string, cert tls.Certificate) error {
	certPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: cert.Leaf.Raw,
	})

	privBytes, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	if err != nil {
		return err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: privBytes,
	})

	_, err = DB.Exec(
		"INSERT INTO certificates(scope, cert_data, private_key_data, expires_at) VALUES(?, ?, ?, ?) ON CONFLICT(scope) DO UPDATE SET cert_data = ?, private_key_data = ?, expires_at = ?",
		scope, certPEM, keyPEM, cert.Leaf.NotAfter,
		certPEM, keyPEM, cert.Leaf.NotAfter,
	)
	return err
}

// MigrateFromDir imports certificates from a directory into the database.
// Only imports if the certificates table is empty (one-time migration).
func (s *CertStore) MigrateFromDir(dir string) error {
	var count int
	err := DB.QueryRow("SELECT COUNT(*) FROM certificates").Scan(&count)
	if err != nil {
		return err
	}
	if count > 0 {
		return nil
	}

	matches, err := filepath.Glob(filepath.Join(dir, "*.crt"))
	if err != nil || len(matches) == 0 {
		return err
	}

	log.Printf("Migrating %d certificates from %s to database", len(matches), dir)
	for _, crtPath := range matches {
		keyPath := strings.TrimSuffix(crtPath, ".crt") + ".key"
		cert, err := tls.LoadX509KeyPair(crtPath, keyPath)
		if err != nil {
			log.Printf("Skipping %s: %v", crtPath, err)
			continue
		}
		if cert.Leaf == nil {
			parsed, err := x509.ParseCertificate(cert.Certificate[0])
			if err != nil {
				continue
			}
			cert.Leaf = parsed
		}

		scope := filepath.Base(crtPath)
		scope = strings.TrimSuffix(scope, ".crt")
		if err := s.writeToDB(scope, cert); err != nil {
			log.Printf("Failed to migrate %s: %v", scope, err)
			continue
		}
	}
	log.Println("Certificate migration complete")
	return nil
}

func createCert(scope string) (tls.Certificate, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	pub := &priv.PublicKey

	serialNumberLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serialNumber, err := rand.Int(rand.Reader, serialNumberLimit)
	if err != nil {
		return tls.Certificate{}, err
	}

	now := time.Now()
	template := x509.Certificate{
		SerialNumber:          serialNumber,
		NotBefore:             now,
		NotAfter:              now.Add(100 * 365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{scope},
		Subject:               pkix.Name{CommonName: scope},
	}

	der, err := x509.CreateCertificate(rand.Reader, &template, &template, pub, priv)
	if err != nil {
		return tls.Certificate{}, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, err
	}

	return tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  crypto.PrivateKey(priv),
		Leaf:        leaf,
	}, nil
}
