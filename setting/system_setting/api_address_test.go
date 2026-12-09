package system_setting

import "testing"

func TestValidateAPIAddress(t *testing.T) {
	for _, value := range []string{"", "https://api.example", "https://api.example/", "http://localhost:3000"} {
		if err := ValidateAPIAddress(value); err != nil {
			t.Errorf("valid address %q: %v", value, err)
		}
	}
	for _, value := range []string{"api.example", "/api", "https://user:password@api.example", "https://@api.example", "https://api.example/v1", "https://api.example?", "https://api.example?key=private", "https://api.example#", "https://api.example#x", "ftp://api.example", " https://api.example", "https://api.example\n", "https:\\api.example", "https://"} {
		if err := ValidateAPIAddress(value); err == nil {
			t.Errorf("invalid address accepted: %q", value)
		}
	}
}

func TestAPIAddressFallsBackToConsoleOnlyWhenUnset(t *testing.T) {
	previousAPI, previousServer := ApiAddress, ServerAddress
	t.Cleanup(func() { ApiAddress, ServerAddress = previousAPI, previousServer })
	ServerAddress = "https://console.example"
	ApiAddress = ""
	if got := GetAPIAddress(); got != ServerAddress {
		t.Fatalf("fallback: %s", got)
	}
	ApiAddress = "https://api.example/"
	if got := GetAPIAddress(); got != "https://api.example" || ServerAddress != "https://console.example" {
		t.Fatalf("independent address: %s, console: %s", got, ServerAddress)
	}
}
