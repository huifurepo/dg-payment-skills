package main

import (
	"context"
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
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type LocalTLSBundle struct {
	Config     *tls.Config
	CACertPath string
	CertPath   string
	KeyPath    string
	TempDir    string
}

func prepareGatewayTLS(dataDir string, ephemeral bool, gatewayHost, customCert, customKey string) (*LocalTLSBundle, error) {
	if customCert != "" || customKey != "" {
		if customCert == "" || customKey == "" {
			return nil, usageError("--gateway-tls-cert and --gateway-tls-key must both be provided")
		}
		cert, err := tls.LoadX509KeyPair(customCert, customKey)
		if err != nil {
			return nil, fmt.Errorf("load gateway TLS keypair: %w", err)
		}
		return &LocalTLSBundle{
			Config: &tls.Config{
				MinVersion:   tls.VersionTLS12,
				Certificates: []tls.Certificate{cert},
			},
			CertPath: customCert,
			KeyPath:  customKey,
		}, nil
	}

	var tlsDir string
	var tempDir string
	if ephemeral {
		var err error
		tlsDir, err = os.MkdirTemp("", "hf-sandbox-tls-")
		if err != nil {
			return nil, err
		}
		tempDir = tlsDir
	} else {
		if dataDir == "" {
			dataDir = defaultDataDir()
		}
		tlsDir = filepath.Join(dataDir, "tls")
		if err := os.MkdirAll(tlsDir, 0o700); err != nil {
			return nil, err
		}
	}

	caCertPath := filepath.Join(tlsDir, "local-sandbox-ca.pem")
	caKeyPath := filepath.Join(tlsDir, "local-sandbox-ca-key.pem")
	leafCertPath := filepath.Join(tlsDir, "local-sandbox-gateway.pem")
	leafKeyPath := filepath.Join(tlsDir, "local-sandbox-gateway-key.pem")

	if !ephemeral && validLocalTLSFiles(caCertPath, caKeyPath, leafCertPath, leafKeyPath, gatewayHost) {
		cert, err := tls.LoadX509KeyPair(leafCertPath, leafKeyPath)
		if err == nil {
			return &LocalTLSBundle{
				Config: &tls.Config{
					MinVersion:   tls.VersionTLS12,
					Certificates: []tls.Certificate{cert},
				},
				CACertPath: caCertPath,
				CertPath:   leafCertPath,
				KeyPath:    leafKeyPath,
			}, nil
		}
	}

	caCert, caKey, caCertPEM, err := loadOrCreateLocalCA(caCertPath, caKeyPath)
	if err != nil {
		return nil, err
	}
	leafCertPEM, leafKeyPEM, err := createLocalGatewayLeaf(caCert, caKey, gatewayHost)
	if err != nil {
		return nil, err
	}
	// Full chain (leaf + CA) in leafCertPath helps clients verify chain smoothly.
	fullChainPEM := append(append([]byte(nil), leafCertPEM...), caCertPEM...)
	if err := os.WriteFile(leafCertPath, fullChainPEM, 0o644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(leafKeyPath, leafKeyPEM, 0o600); err != nil {
		return nil, err
	}
	cert, err := tls.X509KeyPair(fullChainPEM, leafKeyPEM)
	if err != nil {
		return nil, err
	}
	return &LocalTLSBundle{
		Config: &tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{cert},
		},
		CACertPath: caCertPath,
		CertPath:   leafCertPath,
		KeyPath:    leafKeyPath,
		TempDir:    tempDir,
	}, nil
}

func validLocalTLSFiles(caCertPath, caKeyPath, leafCertPath, leafKeyPath, gatewayHost string) bool {
	if !fileExists(caCertPath) || !fileExists(caKeyPath) || !fileExists(leafCertPath) || !fileExists(leafKeyPath) {
		return false
	}
	caBytes, err := os.ReadFile(caCertPath)
	if err != nil {
		return false
	}
	caBlock, _ := pem.Decode(caBytes)
	if caBlock == nil {
		return false
	}
	caCert, err := x509.ParseCertificate(caBlock.Bytes)
	if err != nil || time.Until(caCert.NotAfter) < 24*time.Hour {
		return false
	}
	leafBytes, err := os.ReadFile(leafCertPath)
	if err != nil {
		return false
	}
	leafBlock, _ := pem.Decode(leafBytes)
	if leafBlock == nil {
		return false
	}
	leafCert, err := x509.ParseCertificate(leafBlock.Bytes)
	if err != nil || time.Until(leafCert.NotAfter) < 24*time.Hour {
		return false
	}
	host := strings.TrimSpace(gatewayHost)
	if host != "" {
		if err := leafCert.VerifyHostname(host); err != nil {
			return false
		}
	}
	return leafCert.VerifyHostname("127.0.0.1") == nil && leafCert.VerifyHostname("localhost") == nil
}

func loadOrCreateLocalCA(caCertPath, caKeyPath string) (*x509.Certificate, *ecdsa.PrivateKey, []byte, error) {
	if fileExists(caCertPath) && fileExists(caKeyPath) {
		certBytes, err := os.ReadFile(caCertPath)
		if err == nil {
			keyBytes, kerr := os.ReadFile(caKeyPath)
			if kerr == nil {
				if cb, _ := pem.Decode(certBytes); cb != nil {
					if kb, _ := pem.Decode(keyBytes); kb != nil {
						if cert, cerr := x509.ParseCertificate(cb.Bytes); cerr == nil && time.Until(cert.NotAfter) >= 24*time.Hour {
							if key, kperr := x509.ParseECPrivateKey(kb.Bytes); kperr == nil {
								return cert, key, certBytes, nil
							}
						}
					}
				}
			}
		}
	}

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, err
	}
	serial, err := randomCertSerial()
	if err != nil {
		return nil, nil, nil, err
	}
	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "hf-payment-local-sandbox Local Test CA",
			Organization: []string{"hf-payment-local-sandbox"},
		},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.Add(365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &caKey.PublicKey, caKey)
	if err != nil {
		return nil, nil, nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, nil, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(caKey)
	if err != nil {
		return nil, nil, nil, err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := os.WriteFile(caCertPath, certPEM, 0o644); err != nil {
		return nil, nil, nil, err
	}
	if err := os.WriteFile(caKeyPath, keyPEM, 0o600); err != nil {
		return nil, nil, nil, err
	}
	return cert, caKey, certPEM, nil
}

func createLocalGatewayLeaf(caCert *x509.Certificate, caKey *ecdsa.PrivateKey, gatewayHost string) ([]byte, []byte, error) {
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, err := randomCertSerial()
	if err != nil {
		return nil, nil, err
	}
	dnsNames := []string{"localhost"}
	ips := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}
	host := strings.TrimSpace(gatewayHost)
	if host != "" && host != "localhost" && host != "127.0.0.1" && host != "::1" && host != "0.0.0.0" {
		if ip := net.ParseIP(host); ip != nil {
			ips = append(ips, ip)
		} else {
			dnsNames = append(dnsNames, host)
		}
	}
	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "localhost",
			Organization: []string{"hf-payment-local-sandbox"},
		},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.Add(90 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              dnsNames,
		IPAddresses:           ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		return nil, nil, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(leafKey)
	if err != nil {
		return nil, nil, err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return certPEM, keyPEM, nil
}

func randomCertSerial() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)
	return rand.Int(rand.Reader, limit)
}

func startHTTPSServer(ctx context.Context, host string, port int, tlsCfg *tls.Config, handler http.Handler) (*http.Server, net.Listener, error) {
	if tlsCfg == nil {
		return nil, nil, errors.New("TLS config required")
	}
	rawLn, err := net.Listen("tcp", fmt.Sprintf("%s:%d", host, port))
	if err != nil {
		return nil, nil, err
	}
	ln := tls.NewListener(rawLn, tlsCfg)
	srv := &http.Server{Handler: handler, TLSConfig: tlsCfg, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			panic(err)
		}
	}()
	return srv, ln, nil
}
