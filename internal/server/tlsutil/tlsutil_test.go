package tlsutil

import "testing"

func TestCertStable(t *testing.T) {
	dir := t.TempDir()
	_, fp1, err := EnsureCert(dir)
	if err != nil {
		t.Fatal(err)
	}
	cert, fp2, err := EnsureCert(dir)
	if err != nil {
		t.Fatal(err)
	}
	if fp1 != fp2 || len(fp1) != 64 || Fingerprint(cert.Certificate[0]) != fp1 {
		t.Fatalf("%s != %s", fp1, fp2)
	}
}
