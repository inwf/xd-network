package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"strings"
	"unicode/utf16"
)

var srunBase64 = base64.NewEncoding("LVoJPiCN2R8G90yg+hmFHuacZ1OWMnrsSTXkYpUq/3dlbfKwv6xztjI7DeBE45QA")

type portalCredentials struct {
	password string
	info     string
	checksum string
}

func credentialsForPortal(username, password, ip, token string) (portalCredentials, error) {
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	encoder.SetEscapeHTML(false)
	info := struct {
		Username string `json:"username"`
		Password string `json:"password"`
		IP       string `json:"ip"`
		ACID     string `json:"acid"`
		Version  string `json:"enc_ver"`
	}{username, password, ip, accessID, "srun_bx1"}
	if err := encoder.Encode(info); err != nil {
		return portalCredentials{}, err
	}
	jsonText := strings.TrimSuffix(data.String(), "\n")
	encoded := "{SRBX1}" + srunBase64.EncodeToString(encodeSRBX1(jsonText, token))

	mac := hmac.New(md5.New, []byte(token))
	mac.Write([]byte(password))
	digest := hex.EncodeToString(mac.Sum(nil))
	fields := []string{username, digest, accessID, ip, "200", "1", encoded}
	checksum := sha1.Sum([]byte(token + strings.Join(fields, token)))
	return portalCredentials{password: digest, info: encoded, checksum: hex.EncodeToString(checksum[:])}, nil
}

// SRBX1 使用 JavaScript UTF-16 码元以及修改过的 XXTEA 运算。
func encodeSRBX1(input, token string) []byte {
	units := utf16.Encode([]rune(input))
	words := make([]uint32, (len(units)+3)/4+1)
	packSRBX1(words, units)
	last := len(words) - 1
	words[last] = uint32(len(units))

	var key [4]uint32
	keyUnits := utf16.Encode([]rune(token))
	packSRBX1(key[:], keyUnits[:min(len(keyUnits), 16)])
	var sum uint32
	previous := words[last]
	for range 6 + 52/len(words) {
		sum += 0x9e3779b9
		selector := (sum >> 2) & 3
		for index := range words {
			next := words[(index+1)%len(words)]
			first := (previous >> 5) ^ (next << 2)
			second := (next >> 3) ^ (previous << 4) ^ (sum ^ next)
			third := key[uint32(index&3)^selector] ^ previous
			words[index] += first + second + third
			previous = words[index]
		}
	}
	result := make([]byte, 4*len(words))
	for index, word := range words {
		binary.LittleEndian.PutUint32(result[index*4:], word)
	}
	return result
}

func packSRBX1(words []uint32, units []uint16) {
	for index, unit := range units {
		words[index/4] |= uint32(unit) << (8 * (index % 4))
	}
}
