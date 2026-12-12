// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

// Package tls wraps Go crypto/tls for convenience and consistency.
package tls

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
)

// Config is TLS config used for clients (e.g. MySQL, DynamoDB) and the API.
// Valid combinations of files are:
//
//   - CA: client verifies server with this CA (e.g. Amazon RDS CA)
//   - Cert + Key: client cert (using system CAs), or server cert
//   - CA + Cert + Key: client cert and private CA, or server cert and mTLS
//     (clients must present a cert signed by the CA)
//
// Config does not cache the loaded crypto/tls config: every call to Load or
// LoadServer re-reads the files so that rotated certs are picked up.
type Config struct {
	CA         string `yaml:",omitempty"`
	Cert       string `yaml:",omitempty"`
	Key        string `yaml:",omitempty"`
	SkipVerify bool   `yaml:"skip_verify,omitempty"`
	ServerName string `yaml:"server_name,omitempty"`
}

// Finalize validates the config. It returns an error if any file does not
// exist, cert or key is given without the other, or the files cannot be parsed.
func (c *Config) Finalize() error {
	if c.CA == "" && c.Cert == "" && c.Key == "" {
		return nil // no TLS
	}

	if c.CA != "" && !fileExists(c.CA) {
		return fmt.Errorf("ca: %s: file does not exist", c.CA)
	}
	if c.Cert != "" && !fileExists(c.Cert) {
		return fmt.Errorf("cert: %s: file does not exist", c.Cert)
	}
	if c.Key != "" && !fileExists(c.Key) {
		return fmt.Errorf("key: %s: file does not exist", c.Key)
	}

	if c.Cert == "" && c.Key != "" {
		return fmt.Errorf("key but no cert (need both)")
	}
	if c.Cert != "" && c.Key == "" {
		return fmt.Errorf("cert but no key (need both)")
	}

	// Load to validate the files now rather than on first connect/listen
	_, err := c.Load()
	return err
}

// Set returns true if at least one file is specified, i.e. TLS is enabled.
func (c Config) Set() bool {
	return c.CA != "" || (c.Cert != "" && c.Key != "")
}

// Load returns a client TLS config, or nil if TLS is not Set. Finalize must be
// called first. Files are re-read on every call.
func (c Config) Load() (*tls.Config, error) {
	if !c.Set() {
		return nil, nil
	}

	// ServerName is optional: most callers (net/http, AWS SDK, tls.Dial,
	// go-sql-driver/mysql) set it from the host being dialed. It's still
	// sent as SNI when InsecureSkipVerify is true, but not verified.
	tlsConfig := &tls.Config{
		ServerName:         c.ServerName,
		InsecureSkipVerify: c.SkipVerify,
	}

	// Root CA (optional). Note: this replaces, not extends, the system CAs.
	if c.CA != "" {
		pool, err := c.loadCA()
		if err != nil {
			return nil, err
		}
		tlsConfig.RootCAs = pool
	}

	// Client cert and key (optional)
	if c.Cert != "" && c.Key != "" {
		cert, err := c.loadCert()
		if err != nil {
			return nil, err
		}
		tlsConfig.Certificates = []tls.Certificate{cert}
	}

	return tlsConfig, nil
}

// LoadServer returns a server TLS config, or nil if TLS is not Set. Finalize
// must be called first. A server requires cert and key; if CA is also set,
// clients must present a cert signed by it (mTLS). Files are re-read on every
// call. SkipVerify and ServerName are client-only and ignored.
func (c Config) LoadServer() (*tls.Config, error) {
	if !c.Set() {
		return nil, nil
	}
	if c.Cert == "" || c.Key == "" {
		return nil, fmt.Errorf("server requires cert and key")
	}

	cert, err := c.loadCert()
	if err != nil {
		return nil, err
	}
	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{cert},
	}

	if c.CA != "" {
		pool, err := c.loadCA()
		if err != nil {
			return nil, err
		}
		tlsConfig.ClientCAs = pool
		tlsConfig.ClientAuth = tls.RequireAndVerifyClientCert
	}

	return tlsConfig, nil
}

func (c Config) loadCA() (*x509.CertPool, error) {
	pem, err := os.ReadFile(c.CA)
	if err != nil {
		return nil, fmt.Errorf("ca: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("ca: %s: no valid PEM certificates", c.CA)
	}
	return pool, nil
}

func (c Config) loadCert() (tls.Certificate, error) {
	cert, err := tls.LoadX509KeyPair(c.Cert, c.Key)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("cert/key: %w", err)
	}
	return cert, nil
}

func fileExists(filePath string) bool {
	_, err := os.Stat(filePath)
	return err == nil
}
