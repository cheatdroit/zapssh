package config

import "testing"

func TestCheckAddress(t *testing.T) {
	for addr, ok := range map[string]bool{
		"https://vault.example.com:8200": true,
		"http://127.0.0.1:8200":          true,
		"http://localhost:8200":          true,
		"http://[::1]:8200":              true,
		"http://vault.example.com:8200":  false,
		"http://localhost.example.com":   false,
		"https://user:pw@vault.example":  false,
		"vault.example.com":              false,
		"":                               false,
	} {
		if err := CheckAddress(addr); (err == nil) != ok {
			t.Errorf("%q: %v", addr, err)
		}
	}
}
