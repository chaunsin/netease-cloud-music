// Copyright (c) 2024-2026 chaunsin
// SPDX-License-Identifier: MIT

package crypto

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5" //nolint:gosec // NetEase EAPI and cache formats require MD5 for protocol compatibility.
	cryptorand "crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"strings"
)

const (
	base62            = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	idXORKey1         = "3go8&$8*3*3h0k(2)2"
	cacheKey          = ")(13daqP@ssw0rd~"
	iv                = "0102030405060708"
	presetKey         = "0CoJUm6Qyw8W8jud"
	linuxApiKey       = "rFgB&h#%2?^eDg:Q"
	eApiKey           = "e82ckenh8dichen8"
	eApiFormat        = "%s-36cd479b6b5-%s-36cd479b6b5-%s"
	eApiSlat          = "nobody%suse%smd5forencrypt"
	xeapiSignKey      = "mUHCwVNWJbunMqAHf5MImuirT6plvs6VSFW62MGHstFQxhBGdEoIhLItH3djc4+FB/OKty3+lL2rGeoFBpVe5g==" // xeapi 的 signKey 在 AegisSDK 中以这段 Base64 文本原样参与 HMAC，不需要先做 Base64 解码。
	xeapiStaticKeyHex = "ab1d5a430f6bb04a3f01e81ddd72bd916d5ce591248ac128714806d7f8fb1b84"                         // xeapi 静态密钥为 32 字节 AES-256-ECB key，用于公钥缓存、B 内层和 R 参数加解密。
	publicKey         = `-----BEGIN PUBLIC KEY-----
MIGfMA0GCSqGSIb3DQEBAQUAA4GNADCBiQKBgQDgtQn2JZ34ZC28NWYpAUd98iZ37BUrX/aKzmFbt7clFSs6sXqHauqKWqdtLkF2KexO40H1YTX8z2lSgBBOAxLsvaklV8k4cBFK9snQXE9/DDaFt6Rr7iVZMldczhC0JNgTz+SHXT6CBHuX3e9SdB1Ua44oncaTWz7OBGLbCiK45wIDAQAB
-----END PUBLIC KEY-----`
)

var xeapiStaticKey = mustDecodeHex(xeapiStaticKeyHex)

// AesEncryptCBC 加密.
func AesEncryptCBC(block cipher.Block, plaintext, iv []byte) []byte {
	ciphertext := make([]byte, len(plaintext))
	encrypt := cipher.NewCBCEncrypter(block, iv)
	encrypt.CryptBlocks(ciphertext, plaintext)
	return ciphertext
}

// AesDecryptCBC 解密.
func AesDecryptCBC(block cipher.Block, cipherText, iv []byte) ([]byte, error) {
	if len(iv) != block.BlockSize() {
		return nil, fmt.Errorf("IV length must be %d bytes", block.BlockSize())
	}

	if len(cipherText)%block.BlockSize() != 0 {
		return nil, errors.New("cipherText length is not a multiple of block size")
	}

	data := make([]byte, len(cipherText))
	mode := cipher.NewCBCDecrypter(block, iv)
	mode.CryptBlocks(data, cipherText)
	return data, nil
}

// AesEncryptECB 加密.
func AesEncryptECB(block cipher.Block, plaintext []byte) []byte {
	ciphertext := make([]byte, len(plaintext))

	blockSize := block.BlockSize()
	for i := 0; i < len(plaintext); i += blockSize {
		block.Encrypt(ciphertext[i:i+blockSize], plaintext[i:i+blockSize])
	}
	return ciphertext
}

// AesDecryptECB 解密.
func AesDecryptECB(block cipher.Block, cipherBytes []byte) ([]byte, error) {
	if len(cipherBytes)%block.BlockSize() != 0 {
		return nil, errors.New("cipherBytes length is not a multiple of block size")
	}

	decrypted := make([]byte, len(cipherBytes))
	for i := 0; i < len(cipherBytes); i += block.BlockSize() {
		block.Decrypt(decrypted[i:i+block.BlockSize()], cipherBytes[i:i+block.BlockSize()])
	}
	return decrypted, nil
}

// RsaEncrypt 公钥加密无填充方式.
func RsaEncrypt(ciphertext, key string) (string, error) {
	block, _ := pem.Decode([]byte(key))
	if block == nil {
		return "", errors.New("failed to parse PEM block containing the public key")
	}

	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return "", fmt.Errorf("ParsePKIXPublicKey: %w", err)
	}

	pubKey, ok := pub.(*rsa.PublicKey)
	if !ok {
		return "", errors.New("failed to parse DER encoded public key")
	}

	// weapi 的 encSecKey 使用 RSA no-padding，输出需要补齐到模数字节数对应的 hex 长度。
	c := new(big.Int).SetBytes([]byte(ciphertext))
	// encryptedBytes := c.Exp(c, big.NewInt(int64(pubKey.E)), pubKey.N).Bytes()
	encryptedBytes := c.Exp(c, big.NewInt(int64(pubKey.E)), pubKey.N).FillBytes(make([]byte, pubKey.Size()))
	return hex.EncodeToString(encryptedBytes), nil
}

// Pkcs7Padding 补码,严格遵循 RFC 5652 规范.
func Pkcs7Padding(data []byte, blockSize int) ([]byte, error) {
	if blockSize <= 0 || blockSize > 255 {
		return nil, errors.New("pkcs7: invalid block size")
	}

	padding := blockSize - (len(data) % blockSize)
	if padding == 0 {
		padding = blockSize // 必须添加完整填充块
	}

	// 验证填充值有效性
	if padding < 1 || padding > blockSize {
		return nil, errors.New("pkcs7: invalid padding size")
	}
	return append(data, bytes.Repeat([]byte{byte(padding)}, padding)...), nil
}

// Pkcs7UnPadding removes a PKCS#7 padding suffix. Supplying blockSize enables
// strict validation against the cipher's block size; omitting it preserves the
// legacy behavior.
func Pkcs7UnPadding(data []byte, blockSize ...int) ([]byte, error) {
	if len(blockSize) > 1 {
		return nil, errors.New("pkcs7: expected at most one block size")
	}

	maxPadding := len(data)
	if len(blockSize) > 0 {
		maxPadding = blockSize[0]
		if maxPadding <= 0 || maxPadding > 255 {
			return nil, errors.New("pkcs7: invalid block size")
		}

		if len(data)%maxPadding != 0 {
			return nil, errors.New("pkcs7: input length is not a multiple of the block size")
		}
	}

	if len(data) == 0 {
		return nil, errors.New("pkcs7: empty input data")
	}

	padding := int(data[len(data)-1])
	if padding < 1 || padding > maxPadding {
		return nil, errors.New("pkcs7: invalid padding size")
	}

	// 验证所有填充字节一致
	for i := len(data) - padding; i < len(data); i++ {
		if int(data[i]) != padding {
			return nil, errors.New("pkcs7: invalid padding content")
		}
	}
	return data[:len(data)-padding], nil
}

// WeApiEncrypt 加密.
func WeApiEncrypt(object any) (map[string]string, error) {
	data, err := json.Marshal(object)
	if err != nil {
		return nil, err
	}

	secretKey, err := randomKey()
	if err != nil {
		return nil, fmt.Errorf("randomKey: %w", err)
	}

	encryptText, err := aesEncrypt(string(data), presetKey, iv, "cbc", "base64") //nolint:gosec // WEAPI protocol requires this fixed IV.
	if err != nil {
		return nil, fmt.Errorf("aesEncrypt: %w", err)
	}

	params, err := aesEncrypt(encryptText, secretKey, iv, "cbc", "base64") //nolint:gosec // WEAPI protocol requires this fixed IV.
	if err != nil {
		return nil, fmt.Errorf("aesEncrypt: %w", err)
	}

	encSecKey, err := RsaEncrypt(reverseString(secretKey), publicKey)
	if err != nil {
		return nil, fmt.Errorf("RsaEncrypt: %w", err)
	}
	return map[string]string{
		"params":    params,
		"encSecKey": encSecKey,
	}, nil
}

// WeApiDecrypt 解密 TODO: 由于拿不到私钥则不能解密.
func WeApiDecrypt(params, encSecKey string) (map[string]string, error) {
	panic("unrealized")
}

// LinuxApiEncrypt 加密.
func LinuxApiEncrypt(object any) (map[string]string, error) {
	data, err := json.Marshal(object)
	if err != nil {
		return nil, err
	}

	ciphertext, err := aesEncrypt(string(data), linuxApiKey, "", "ecb", "hex") //nolint:gosec // ECB mode does not use the IV argument, and Linux API format is fixed.
	if err != nil {
		return nil, fmt.Errorf("aesEncrypt: %w", err)
	}
	return map[string]string{"eparams": ciphertext}, nil
}

// LinuxApiDecrypt 解密.
func LinuxApiDecrypt(cipherText string) ([]byte, error) {
	plaintext, err := aesDecrypt(cipherText, linuxApiKey, "", "ecb", "hex")
	if err != nil {
		return nil, fmt.Errorf("aesDecrypt: %w", err)
	}
	return plaintext, nil
}

// EApiEncrypt 加密
// 通常在MAC、windows、android、ios中使用
// Pending: 貌似当url为空时存在问题,网易接口加密返回中有不带url的情况，
// 例如: DCC52B3013E9B66C038F8E027E580ECEDF84E0F44CB93FC365BED7B646A9BC08 .
func EApiEncrypt(requestURL string, object any) (map[string]string, error) {
	// 需要替换路由地址,不然会出现接口未找到错误
	requestURL = strings.Replace(requestURL, "eapi", "api", 1)

	data, err := json.Marshal(object)
	if err != nil {
		return nil, err
	}

	text := fmt.Sprintf(eApiFormat, requestURL, string(data), digest(requestURL, string(data)))
	// fmt.Println("payload:", text)

	ciphertext, err := aesEncrypt(text, eApiKey, "", "ecb", "HEX") //nolint:gosec // ECB mode does not use the IV argument, and EAPI format is fixed.
	if err != nil {
		return nil, fmt.Errorf("aesEncrypt: %w", err)
	}
	return map[string]string{"params": ciphertext}, nil
}

// EApiDecrypt 解密,当解析请求参数是encode使用hex,当解析请求响应参数为空相当于二进制.
func EApiDecrypt(ciphertext, encode string) ([]byte, error) {
	plaintext, err := aesDecrypt(ciphertext, eApiKey, "", "ecb", encode)
	if err != nil {
		return nil, fmt.Errorf("aesDecrypt: %w", err)
	}
	return plaintext, nil
}

// CacheKeyEncrypt 生成缓存 key.
func CacheKeyEncrypt(data string) (string, error) {
	block, err := aes.NewCipher([]byte(cacheKey))
	if err != nil {
		return "", fmt.Errorf("NewCipher: %w", err)
	}

	padding, err := Pkcs7Padding([]byte(data), block.BlockSize())
	if err != nil {
		return "", fmt.Errorf("Pkcs7Padding: %w", err)
	}

	encrypted := AesEncryptECB(block, padding)
	return base64.StdEncoding.EncodeToString(encrypted), nil
}

// CacheKeyDecrypt 解密缓存 key.
func CacheKeyDecrypt(data string) (string, error) {
	encrypted, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return "", err
	}

	block, err := aes.NewCipher([]byte(cacheKey))
	if err != nil {
		return "", fmt.Errorf("NewCipher: %w", err)
	}

	decrypted, err := AesDecryptECB(block, encrypted)
	if err != nil {
		return "", fmt.Errorf("AesDecryptECB: %w", err)
	}

	plaintext, err := Pkcs7UnPadding(decrypted, block.BlockSize())
	if err != nil {
		return "", fmt.Errorf("Pkcs7UnPadding: %w", err)
	}
	return string(plaintext), nil
}

// HexDigest returns the lowercase MD5 digest of text.
func HexDigest(text string) string {
	digest := legacyMD5([]byte(text))
	return hex.EncodeToString(digest[:])
}

// DLLEncodeID
// region cloudmusic.dll (Windows) security.
// XORs bytes then returns its base64 MD5 hash. Used in encodeAnonymousId
// Searching for ID_XOR_KEY_1 in cloudmusic.dll will get you to their implementation.
func DLLEncodeID(someID string) (string, error) {
	var (
		inputBytes = []byte(someID)
		xor        = make([]byte, len(inputBytes))
		keyLength  = len(idXORKey1)
	)

	// 执行异或操作
	for i, c := range inputBytes {
		xor[i] = c ^ idXORKey1[i%keyLength]
	}

	// 计算MD5哈希+Base64编码
	digest := legacyMD5(xor)
	return base64.URLEncoding.EncodeToString(digest[:]), nil
}

// Anonymous 匿名用户生成.
func Anonymous(deviceId string) (string, error) {
	encodedID, err := DLLEncodeID(deviceId)
	if err != nil {
		return "", fmt.Errorf("DLLEncodeID: %w", err)
	}
	// 构建username内容
	content := fmt.Sprintf("%s %s", deviceId, encodedID)
	// fmt.Printf("deviceId: %s, encodedID: %s\n", deviceIdencodedID)
	username := base64.URLEncoding.EncodeToString([]byte(content))
	return username, nil
}

func mustDecodeHex(s string) []byte {
	data, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return data
}

func randomKey() (string, error) {
	var (
		alphabetSize = big.NewInt(int64(len(base62)))
		key          = make([]byte, aes.BlockSize)
	)

	for i := range key {
		index, err := cryptorand.Int(cryptorand.Reader, alphabetSize)
		if err != nil {
			return "", fmt.Errorf("rand.Int: %w", err)
		}

		key[i] = base62[index.Int64()]
	}
	return string(key), nil
}

func reverseString(str string) string {
	runes := []rune(str)
	for i, j := 0, len(runes)-1; i < j; i, j = i+1, j-1 {
		runes[i], runes[j] = runes[j], runes[i]
	}
	return string(runes)
}

func digest(requestURL, data string) string {
	message := fmt.Sprintf(eApiSlat, requestURL, data)
	return fmt.Sprintf("%x", legacyMD5([]byte(message)))
}

func legacyMD5(data []byte) [md5.Size]byte {
	return md5.Sum(data) //nolint:gosec // This helper is used only by legacy NetEase wire formats.
}

// aesEncrypt 加密.
func aesEncrypt(text, key, iv, mode, format string) (string, error) {
	// fmt.Printf("[aesEncrypt] request mode=%s format=%s\n", mode, format)
	block, err := aes.NewCipher([]byte(key))
	if err != nil {
		return "", fmt.Errorf("NewCipher: %w", err)
	}

	padding, err := Pkcs7Padding([]byte(text), block.BlockSize())
	if err != nil {
		return "", fmt.Errorf("Pkcs7Padding: %w", err)
	}

	var cipherText []byte

	switch mode {
	case "cbc":
		cipherText = AesEncryptCBC(block, padding, []byte(iv))
	case "ecb":
		cipherText = AesEncryptECB(block, padding)
	default:
		return "", fmt.Errorf("%s unknown mode", mode)
	}

	switch format {
	case "base64":
		return base64.StdEncoding.EncodeToString(cipherText), nil
	case "hex":
		return hex.EncodeToString(cipherText), nil
	case "HEX":
		return strings.ToUpper(hex.EncodeToString(cipherText)), nil
	default:
		return "", fmt.Errorf("%s unknown format", format)
	}
}

// aesDecrypt 解密.
func aesDecrypt(cipherText, key, iv, mode, encode string) ([]byte, error) {
	// fmt.Printf("[aesDecrypt] request mode=%s encode=%s\n", mode, encode)
	block, err := aes.NewCipher([]byte(key))
	if err != nil {
		return nil, fmt.Errorf("NewCipher: %w", err)
	}

	var data []byte

	switch encode {
	case "base64":
		data, err = base64.StdEncoding.DecodeString(cipherText)
	case "hex", "HEX":
		data, err = hex.DecodeString(cipherText)
	case "":
		data = []byte(cipherText)
	default:
		return nil, fmt.Errorf("%s unknown encode", encode)
	}

	if err != nil {
		return nil, fmt.Errorf("encode: %w", err)
	}

	var text []byte

	switch mode {
	case "cbc":
		// 这里不需要Pkcs7UnPadding?
		text, err = AesDecryptCBC(block, data, []byte(iv))
	case "ecb":
		text, err = AesDecryptECB(block, data)
	default:
		return nil, fmt.Errorf("%s unknown mode", mode)
	}

	if err != nil {
		return nil, fmt.Errorf("mode: %w", err)
	}

	text, err = Pkcs7UnPadding(text, block.BlockSize())
	if err != nil {
		return nil, fmt.Errorf("Pkcs7UnPadding: %w", err)
	}
	return text, nil
}

func aesECBEncrypt(key, plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("aes.NewCipher: %w", err)
	}

	padded, err := Pkcs7Padding(plaintext, block.BlockSize())
	if err != nil {
		return nil, fmt.Errorf("Pkcs7Padding: %w", err)
	}
	return AesEncryptECB(block, padded), nil
}

func aesECBDecrypt(key, ciphertext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("aes.NewCipher: %w", err)
	}

	decrypted, err := AesDecryptECB(block, ciphertext)
	if err != nil {
		return nil, err
	}
	return Pkcs7UnPadding(decrypted, block.BlockSize())
}
