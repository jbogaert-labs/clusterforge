package monagent

import (
	"crypto/sha1" //nolint:gosec // how Windows derives a service SID, not a secret
	"encoding/binary"
	"fmt"
	"strings"
	"unicode/utf16"
)

// serviceSID is the SID Windows gives the own account of a service
// (NT SERVICE\<name>). It follows from the name, so rights can be granted
// before the service exists.
func serviceSID(name string) string {
	h := sha1.New() //nolint:gosec // see above
	for _, u := range utf16.Encode([]rune(strings.ToUpper(name))) {
		_ = binary.Write(h, binary.LittleEndian, u)
	}
	sum := h.Sum(nil)
	sid := "S-1-5-80"
	for i := 0; i < len(sum); i += 4 {
		sid += fmt.Sprintf("-%d", binary.LittleEndian.Uint32(sum[i:]))
	}
	return sid
}
