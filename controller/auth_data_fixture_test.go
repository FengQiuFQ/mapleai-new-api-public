package controller

import "github.com/QuantumNous/new-api/common"

// Direct model fixtures bypass production startup and configure an isolated key.
func init() {
	if err := common.ConfigureAuthDataKey("000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"); err != nil {
		panic(err)
	}
}
