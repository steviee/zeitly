package tlsutil

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"testing"
)

func TestKeyPin(t *testing.T) {
	cert, _, err := EnsureCert(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pin, err := KeyPin(cert)
	leaf, _ := x509.ParseCertificate(cert.Certificate[0])
	der, _ := x509.MarshalPKIXPublicKey(leaf.PublicKey)
	sum := sha256.Sum256(der)
	if want := "sha256//" + base64.StdEncoding.EncodeToString(sum[:]); err != nil || pin != want {
		t.Fatalf("%v %q, want %q", err, pin, want)
	}
}
