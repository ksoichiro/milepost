package release

import (
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
)

// publicKeys are the keys a build may be signed with, in base64. The private
// ones are secrets of the GitHub environment `builds`. How to create and change
// them: deploy/README.md, "Signed builds".
var publicKeys = []string{
	"diHTNooejt5a0wo4DFi1J4lWonE4cW6v+KPnX6q0/Zg=",
}

// PublicKeys returns the keys this binary trusts.
func PublicKeys() []ed25519.PublicKey {
	keys := make([]ed25519.PublicKey, 0, len(publicKeys))
	for _, s := range publicKeys {
		k, err := base64.StdEncoding.DecodeString(s)
		if err != nil || len(k) != ed25519.PublicKeySize {
			// A constant of the source, which a test reads too.
			panic(fmt.Sprintf("release: bad public key %q", s))
		}
		keys = append(keys, k)
	}
	return keys
}
