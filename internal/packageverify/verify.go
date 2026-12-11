package packageverify

import (
	"archive/zip"
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"steam-buff-extension-installer/internal/model"
	"steam-buff-extension-installer/internal/release"
)

const (
	MaxPackageBytes  int64 = 256 << 20
	MaxManifestBytes       = 4 << 20
)

type Result struct {
	SHA256          string
	Size            int64
	ExtensionID     string
	Version         string
	ManifestVersion int
	Format          int
}

func VerifyFile(path string, expected model.ReleaseEntry) (Result, error) {
	var result Result
	file, err := os.Open(path)
	if err != nil {
		return result, err
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		return result, err
	}
	if stat.Size() <= 0 || stat.Size() > MaxPackageBytes {
		return result, fmt.Errorf("CRX 文件大小无效：%d", stat.Size())
	}
	data, err := io.ReadAll(io.LimitReader(file, MaxPackageBytes+1))
	if err != nil {
		return result, err
	}
	if int64(len(data)) != stat.Size() {
		return result, fmt.Errorf("CRX 文件读取长度不一致")
	}
	return VerifyBytes(data, expected)
}

func VerifyBytes(data []byte, expected model.ReleaseEntry) (Result, error) {
	var result Result
	result.Size = int64(len(data))
	if result.Size != expected.Size || result.Size > MaxPackageBytes {
		return result, fmt.Errorf("CRX 大小不匹配：期望 %d，实际 %d", expected.Size, result.Size)
	}
	hash := sha256.Sum256(data)
	result.SHA256 = hex.EncodeToString(hash[:])
	if !strings.EqualFold(result.SHA256, expected.SHA256) {
		return result, fmt.Errorf("CRX SHA-256 不匹配：期望 %s，实际 %s", expected.SHA256, result.SHA256)
	}
	if len(data) < 12 || string(data[:4]) != "Cr24" {
		return result, fmt.Errorf("不是有效的 CRX 文件")
	}
	version := binary.LittleEndian.Uint32(data[4:8])
	var archive []byte
	var err error
	switch version {
	case 2:
		result.Format = 2
		archive, result.ExtensionID, err = verifyCRX2(data)
	case 3:
		result.Format = 3
		archive, result.ExtensionID, err = verifyCRX3(data)
	default:
		return result, fmt.Errorf("不支持的 CRX 格式：%d", version)
	}
	if err != nil {
		return result, err
	}
	if result.ExtensionID != strings.ToLower(expected.ExtensionID) {
		return result, fmt.Errorf("扩展 ID 不匹配：期望 %s，实际 %s", expected.ExtensionID, result.ExtensionID)
	}
	manifest, err := readManifest(archive)
	if err != nil {
		return result, err
	}
	if manifest.Version != expected.Version {
		return result, fmt.Errorf("Manifest 版本不匹配：期望 %s，实际 %s", expected.Version, manifest.Version)
	}
	if _, err := release.ParseVersion(manifest.Version); err != nil {
		return result, err
	}
	if manifest.ManifestVersion != 2 && manifest.ManifestVersion != 3 {
		return result, fmt.Errorf("不支持的 Manifest 版本：%d", manifest.ManifestVersion)
	}
	result.Version = manifest.Version
	result.ManifestVersion = manifest.ManifestVersion
	return result, nil
}

type manifest struct {
	ManifestVersion int    `json:"manifest_version"`
	Version         string `json:"version"`
}

func readManifest(archive []byte) (manifest, error) {
	var out manifest
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return out, fmt.Errorf("CRX ZIP 内容无效：%w", err)
	}
	var found bool
	for _, item := range reader.File {
		if strings.ReplaceAll(item.Name, "\\", "/") != "manifest.json" {
			continue
		}
		if found {
			return out, fmt.Errorf("CRX 包含重复的 manifest.json")
		}
		found = true
		if item.UncompressedSize64 > MaxManifestBytes {
			return out, fmt.Errorf("manifest.json 超过大小上限")
		}
		handle, err := item.Open()
		if err != nil {
			return out, err
		}
		data, readErr := io.ReadAll(io.LimitReader(handle, MaxManifestBytes+1))
		handle.Close()
		if readErr != nil {
			return out, readErr
		}
		if len(data) > MaxManifestBytes {
			return out, fmt.Errorf("manifest.json 超过大小上限")
		}
		if err := json.Unmarshal(data, &out); err != nil {
			return out, fmt.Errorf("manifest.json 无效：%w", err)
		}
	}
	if !found || out.Version == "" {
		return out, fmt.Errorf("CRX 缺少有效的 manifest.json")
	}
	return out, nil
}

// CRX2 的既有签名格式为 RSA PKCS#1 v1.5 与 SHA-1，发布清单仍使用 SHA-256
func verifyCRX2(data []byte) ([]byte, string, error) {
	if len(data) < 16 {
		return nil, "", fmt.Errorf("CRX2 头部不完整")
	}
	pubLen := uint64(binary.LittleEndian.Uint32(data[8:12]))
	sigLen := uint64(binary.LittleEndian.Uint32(data[12:16]))
	if pubLen == 0 || sigLen == 0 || pubLen+sigLen >= uint64(len(data)-16) {
		return nil, "", fmt.Errorf("CRX2 公钥或签名长度无效")
	}
	pub := data[16 : 16+pubLen]
	sig := data[16+pubLen : 16+pubLen+sigLen]
	archive := data[16+pubLen+sigLen:]
	key, err := x509.ParsePKIXPublicKey(pub)
	if err != nil {
		return nil, "", fmt.Errorf("解析 CRX2 公钥失败：%w", err)
	}
	rsaKey, ok := key.(*rsa.PublicKey)
	if !ok {
		return nil, "", fmt.Errorf("CRX2 公钥不是 RSA")
	}
	digest := sha1.Sum(archive)
	if err := rsa.VerifyPKCS1v15(rsaKey, crypto.SHA1, digest[:], sig); err != nil {
		return nil, "", fmt.Errorf("CRX2 签名无效：%w", err)
	}
	return archive, extensionID(sha256PublicID(pub)), nil
}

// 字段 10000 是被签名的 SignedData，字段 2/3 才是签名证明
// https://chromium.googlesource.com/chromium/src/+/main/components/crx_file/crx3.proto
func verifyCRX3(data []byte) ([]byte, string, error) {
	headerLen := uint64(binary.LittleEndian.Uint32(data[8:12]))
	if headerLen == 0 || headerLen >= uint64(len(data)-12) {
		return nil, "", fmt.Errorf("CRX3 头部长度无效")
	}
	fields, err := protobufFields(data[12 : 12+headerLen])
	if err != nil {
		return nil, "", fmt.Errorf("解析 CRX3 头部失败：%w", err)
	}
	signed := protoBytes(fields, 10000)
	signedFields, err := protobufFields(signed)
	if err != nil {
		return nil, "", fmt.Errorf("解析 CRX3 SignedData 失败：%w", err)
	}
	id := protoBytes(signedFields, 1)
	if len(id) != 16 {
		return nil, "", fmt.Errorf("CRX3 SignedData 缺少扩展 ID")
	}
	archive := data[12+headerLen:]
	hash := sha256.New()
	hash.Write([]byte("CRX3 SignedData\x00"))
	hash.Write(binary.LittleEndian.AppendUint32(nil, uint32(len(signed))))
	hash.Write(signed)
	hash.Write(archive)
	digest := hash.Sum(nil)

	found := false
	for _, field := range fields {
		if field.number != 2 && field.number != 3 {
			continue
		}
		proof, err := protobufFields(field.bytes)
		if err != nil {
			return nil, "", fmt.Errorf("解析 CRX3 签名证明失败：%w", err)
		}
		pub, sig := protoBytes(proof, 1), protoBytes(proof, 2)
		key, err := x509.ParsePKIXPublicKey(pub)
		if err != nil {
			return nil, "", fmt.Errorf("解析 CRX3 公钥失败：%w", err)
		}
		if err := verifyProof(field.number, key, digest, sig); err != nil {
			return nil, "", fmt.Errorf("CRX3 签名无效：%w", err)
		}
		found = found || bytes.Equal(sha256PublicID(pub), id)
	}
	if !found {
		return nil, "", fmt.Errorf("CRX3 缺少与扩展 ID 一致的签名证明")
	}
	return archive, extensionID(id), nil
}

func verifyProof(field uint64, key any, digest, sig []byte) error {
	switch publicKey := key.(type) {
	case *rsa.PublicKey:
		if field == 2 {
			return rsa.VerifyPKCS1v15(publicKey, crypto.SHA256, digest, sig)
		}
	case *ecdsa.PublicKey:
		if field == 3 {
			if ecdsa.VerifyASN1(publicKey, digest, sig) {
				return nil
			}
			return fmt.Errorf("ECDSA 签名不匹配")
		}
	}
	return fmt.Errorf("CRX3 公钥与签名算法不匹配")
}

type protoField struct {
	number uint64
	wire   uint64
	bytes  []byte
}

func protoBytes(fields []protoField, number uint64) []byte {
	var value []byte
	for _, field := range fields {
		if field.number == number && field.wire == 2 {
			value = field.bytes
		}
	}
	return value
}

func protobufFields(data []byte) ([]protoField, error) {
	var fields []protoField
	for pos := 0; pos < len(data); {
		key, n := binary.Uvarint(data[pos:])
		if n <= 0 || key < 8 {
			return nil, fmt.Errorf("Protobuf 字段标识无效")
		}
		pos += n
		number, wire := key>>3, key&7
		field := protoField{number: number, wire: wire}
		switch wire {
		case 0:
			_, n = binary.Uvarint(data[pos:])
			if n <= 0 {
				return nil, fmt.Errorf("Protobuf 整数字段无效")
			}
			pos += n
		case 1:
			if len(data)-pos < 8 {
				return nil, io.ErrUnexpectedEOF
			}
			pos += 8
		case 2:
			length, size := binary.Uvarint(data[pos:])
			if size <= 0 || length > uint64(len(data)-pos-size) {
				return nil, fmt.Errorf("Protobuf 字段长度无效")
			}
			pos += size
			field.bytes = data[pos : pos+int(length)]
			pos += int(length)
		case 5:
			if len(data)-pos < 4 {
				return nil, io.ErrUnexpectedEOF
			}
			pos += 4
		default:
			return nil, fmt.Errorf("不支持的 Protobuf wire type：%d", wire)
		}
		fields = append(fields, field)
	}
	return fields, nil
}

func sha256PublicID(publicKey []byte) []byte {
	digest := sha256.Sum256(publicKey)
	return digest[:16]
}

func extensionID(id []byte) string {
	var out strings.Builder
	for _, value := range id {
		out.WriteByte('a' + (value >> 4))
		out.WriteByte('a' + (value & 0x0f))
	}
	return out.String()
}
