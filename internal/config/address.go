package config

import "regexp"

var hexAddressPattern = regexp.MustCompile(`^0x[0-9a-fA-F]{40}$`)

// isHexAddress reports whether value is a 0x-prefixed 20-byte hex EVM address.
func isHexAddress(value string) bool {
	return hexAddressPattern.MatchString(value)
}
