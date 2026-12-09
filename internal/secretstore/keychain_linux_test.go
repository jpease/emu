package secretstore

import "testing"

func TestDefaultKeychainRefusesOnLinux(t *testing.T) {
	kc := defaultKeychain()
	if _, err := kc.Key("a"); err != errNoKeychain {
		t.Errorf("Key: %v", err)
	}
	if err := kc.SetKey("a", "k"); err != errNoKeychain {
		t.Errorf("SetKey: %v", err)
	}
}
