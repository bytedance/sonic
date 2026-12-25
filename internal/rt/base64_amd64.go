//go:build amd64 && go1.17 && !go1.28
// +build amd64,go1.17,!go1.28

package rt

import (
	"encoding/base64"
	"github.com/cloudwego/base64x"
	_ "unsafe"
)

func DecodeBase64(raw []byte) ([]byte, error) {
	// Use the upper bound (len+3)/4*3 rather than base64x.DecodedLen (which
	// historically returned n/4*3 and under-counted 4k+3 short padded tails).
	size := int((uint(len(raw)) + 3) / 4 * 3)
	ret := make([]byte, size)
	n, err := base64x.StdEncoding.Decode(ret, raw)
	if err != nil {
		return nil, err
	}
	if n < 0 || n > len(ret) {
		return nil, base64.CorruptInputError(len(raw))
	}
	return ret[:n], nil
}

func EncodeBase64ToString(src []byte) string {
	return base64x.StdEncoding.EncodeToString(src)
}

func EncodeBase64(buf []byte, src []byte) []byte {
	if len(src) == 0 {
		return append(buf, '"', '"')
	}
	buf = append(buf, '"')
	need := base64x.StdEncoding.EncodedLen(len(src))
	if cap(buf)-len(buf) < need {
		tmp := make([]byte, len(buf), len(buf)+need*2)
		copy(tmp, buf)
		buf = tmp
	}
	base64x.StdEncoding.Encode(buf[len(buf):cap(buf)], src)
	buf = buf[:len(buf)+need]
	buf = append(buf, '"')
	return buf
}

//go:linkname SubrB64Decode github.com/cloudwego/base64x._subr__b64decode
var SubrB64Decode uintptr

//go:linkname SubrB64Encode github.com/cloudwego/base64x._subr__b64encode
var SubrB64Encode uintptr
