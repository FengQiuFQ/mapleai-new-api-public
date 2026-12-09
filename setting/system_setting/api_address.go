package system_setting

import (
	"errors"
	"net/url"
	"strings"
)

var ApiAddress = ""

func GetAPIAddress() string {
	if ApiAddress != "" {
		return strings.TrimRight(ApiAddress, "/")
	}
	return strings.TrimRight(ServerAddress, "/")
}

// ValidateAPIAddress keeps inference clients separate from console callbacks.
func ValidateAPIAddress(value string) error {
	if value == "" {
		return nil
	}
	u, err := url.Parse(value)
	if err != nil || strings.TrimSpace(value) != value || strings.ContainsAny(value, "\\?#") ||
		(u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.Opaque != "" {
		return errors.New("API address must be an absolute HTTP(S) origin without credentials, path, query, or fragment")
	}
	return nil
}
