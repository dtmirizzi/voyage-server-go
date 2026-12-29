package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"sync"
)

const (
	// DefaultVersion is the MapleStory protocol version used by Voyage-Server.
	// Ported from constants/net/ServerConstants.java:VERSION.
	DefaultVersion uint16 = 83

	// MapleAESOFB processes payloads in chunks of 0x5B0 (1456) bytes for the first
	// chunk and 0x5B4 (1460) bytes for every subsequent chunk, restarting the
	// 16-byte OFB state from multiplyBytes(iv, 4, 4) at each chunk boundary.
	// Ported from net/encryption/MapleAESOFB.java:crypt.
	firstChunkLen = 0x5B0
	nextChunkLen  = 0x5B4
)

var (
	// ErrInvalidHeader is returned when a packet's 4-byte header does not match
	// the expected IV and protocol version.
	// Mirrors net/netty/InvalidPacketHeaderException.java.
	ErrInvalidHeader = errors.New("crypto: invalid packet header")

	// ErrTruncatedPacket is returned when a framed packet is shorter than its
	// 4-byte header or declared payload length.
	ErrTruncatedPacket = errors.New("crypto: truncated packet")
)

// aesKey is the fixed 32-byte AES-256 key used by MapleStory v83.
// Ported from net/encryption/MapleAESOFB.java:skey.
var aesKey = [32]byte{
	0x13, 0x00, 0x00, 0x00,
	0x08, 0x00, 0x00, 0x00,
	0x06, 0x00, 0x00, 0x00,
	0xB4, 0x00, 0x00, 0x00,
	0x1B, 0x00, 0x00, 0x00,
	0x0F, 0x00, 0x00, 0x00,
	0x33, 0x00, 0x00, 0x00,
	0x52, 0x00, 0x00, 0x00,
}

// funnyBytes is the 256-byte S-box used to advance the 4-byte session IV.
// Ported from net/encryption/MapleAESOFB.java:funnyBytes.
var funnyBytes = [256]byte{
	0xEC, 0x3F, 0x77, 0xA4, 0x45, 0xD0, 0x71, 0xBF,
	0xB7, 0x98, 0x20, 0xFC, 0x4B, 0xE9, 0xB3, 0xE1,
	0x5C, 0x22, 0xF7, 0x0C, 0x44, 0x1B, 0x81, 0xBD,
	0x63, 0x8D, 0xD4, 0xC3, 0xF2, 0x10, 0x19, 0xE0,
	0xFB, 0xA1, 0x6E, 0x66, 0xEA, 0xAE, 0xD6, 0xCE,
	0x06, 0x18, 0x4E, 0xEB, 0x78, 0x95, 0xDB, 0xBA,
	0xB6, 0x42, 0x7A, 0x2A, 0x83, 0x0B, 0x54, 0x67,
	0x6D, 0xE8, 0x65, 0xE7, 0x2F, 0x07, 0xF3, 0xAA,
	0x27, 0x7B, 0x85, 0xB0, 0x26, 0xFD, 0x8B, 0xA9,
	0xFA, 0xBE, 0xA8, 0xD7, 0xCB, 0xCC, 0x92, 0xDA,
	0xF9, 0x93, 0x60, 0x2D, 0xDD, 0xD2, 0xA2, 0x9B,
	0x39, 0x5F, 0x82, 0x21, 0x4C, 0x69, 0xF8, 0x31,
	0x87, 0xEE, 0x8E, 0xAD, 0x8C, 0x6A, 0xBC, 0xB5,
	0x6B, 0x59, 0x13, 0xF1, 0x04, 0x00, 0xF6, 0x5A,
	0x35, 0x79, 0x48, 0x8F, 0x15, 0xCD, 0x97, 0x57,
	0x12, 0x3E, 0x37, 0xFF, 0x9D, 0x4F, 0x51, 0xF5,
	0xA3, 0x70, 0xBB, 0x14, 0x75, 0xC2, 0xB8, 0x72,
	0xC0, 0xED, 0x7D, 0x68, 0xC9, 0x2E, 0x0D, 0x62,
	0x46, 0x17, 0x11, 0x4D, 0x6C, 0xC4, 0x7E, 0x53,
	0xC1, 0x25, 0xC7, 0x9A, 0x1C, 0x88, 0x58, 0x2C,
	0x89, 0xDC, 0x02, 0x64, 0x40, 0x01, 0x5D, 0x38,
	0xA5, 0xE2, 0xAF, 0x55, 0xD5, 0xEF, 0x1A, 0x7C,
	0xA7, 0x5B, 0xA6, 0x6F, 0x86, 0x9F, 0x73, 0xE6,
	0x0A, 0xDE, 0x2B, 0x99, 0x4A, 0x47, 0x9C, 0xDF,
	0x09, 0x76, 0x9E, 0x30, 0x0E, 0xE4, 0xB2, 0x94,
	0xA0, 0x3B, 0x34, 0x1D, 0x28, 0x0F, 0x36, 0xE3,
	0x23, 0xB4, 0x03, 0xD8, 0x90, 0xC8, 0x3C, 0xFE,
	0x5E, 0x32, 0x24, 0x50, 0x1F, 0x3A, 0x43, 0x8A,
	0x96, 0x41, 0x74, 0xAC, 0x52, 0x33, 0xF0, 0xD9,
	0x29, 0x80, 0xB1, 0x16, 0xD3, 0xAB, 0x91, 0xB9,
	0x84, 0x7F, 0x61, 0x1E, 0xCF, 0xC5, 0xD1, 0x56,
	0x3D, 0xCA, 0xF4, 0x05, 0xC6, 0xE5, 0x08, 0x49,
}

// GenerateSendIV generates a fresh server-to-client 4-byte IV.
// Ported from net/encryption/InitializationVector.java:generateSend.
func GenerateSendIV() [4]byte {
	return [4]byte{82, 48, 120, randomIVByte()}
}

// GenerateRecvIV generates a fresh client-to-server 4-byte IV.
// Ported from net/encryption/InitializationVector.java:generateReceive.
func GenerateRecvIV() [4]byte {
	return [4]byte{70, 114, 122, randomIVByte()}
}

// randomIVByte returns a random byte for the 4th IV octet.
// Mirrors net/encryption/InitializationVector.java:getRandomByte (which uses
// (byte)(Math.random() * 255); all 256 byte values are valid on the wire).
func randomIVByte() byte {
	var b [1]byte
	_, _ = rand.Read(b[:])
	return b[0]
}

// MapleAESOFB implements the MapleStory v83 AES-256-OFB session cipher,
// per-packet IV morphing, and 4-byte packet length header framing.
//
// All methods are safe for concurrent use.
// Ported from net/encryption/MapleAESOFB.java.
type MapleAESOFB struct {
	mu           sync.Mutex
	block        cipher.Block
	iv           [4]byte
	mapleVersion uint16
}

// NewMapleAESOFB constructs a MapleAESOFB cipher with the given 4-byte initial
// IV and protocol version (stored byte-swapped to match Java).
// Ported from net/encryption/MapleAESOFB.java:MapleAESOFB(InitializationVector, short).
func NewMapleAESOFB(iv [4]byte, mapleVersion uint16) *MapleAESOFB {
	block, err := aes.NewCipher(aesKey[:])
	if err != nil {
		panic(fmt.Sprintf("crypto: failed to initialize AES-256 cipher: %v", err))
	}
	swapped := ((mapleVersion >> 8) & 0xFF) | ((mapleVersion << 8) & 0xFF00)
	return &MapleAESOFB{
		block:        block,
		iv:           iv,
		mapleVersion: swapped,
	}
}

// IV returns a snapshot of the current 4-byte initialization vector.
func (c *MapleAESOFB) IV() [4]byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.iv
}

// String formats the current IV identically to MapleAESOFB.toString.
// Ported from net/encryption/MapleAESOFB.java:toString.
func (c *MapleAESOFB) String() string {
	iv := c.IV()
	return fmt.Sprintf("IV: %02X %02X %02X %02X", iv[0], iv[1], iv[2], iv[3])
}

// multiplyIV repeats the 4-byte IV 4 times to produce a 16-byte AES block.
// Ported from net/encryption/MapleAESOFB.java:multiplyBytes(iv, 4, 4).
func multiplyIV(iv [4]byte) [16]byte {
	var out [16]byte
	for x := 0; x < 16; x++ {
		out[x] = iv[x%4]
	}
	return out
}

// Crypt XORs data in place with the Maple AES-256-OFB keystream, advances the
// IV once via NextIV, and returns data.
//
// In Java, Cipher.getInstance("AES") defaults to AES/ECB/PKCS5Padding; calling
// doFinal on the 16-byte myIv produces 32 bytes whose first 16 bytes are the
// raw single-block AES-256 encryption of myIv, which System.arraycopy copies
// back into myIv. Using block.Encrypt produces the exact same 16 bytes.
//
// Ported from net/encryption/MapleAESOFB.java:crypt and updateIv.
func (c *MapleAESOFB) Crypt(data []byte) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cryptLocked(data)
}

func (c *MapleAESOFB) cryptLocked(data []byte) []byte {
	remaining := len(data)
	llength := firstChunkLen
	start := 0

	for remaining > 0 {
		myIV := multiplyIV(c.iv)
		if remaining < llength {
			llength = remaining
		}
		for x := start; x < start+llength; x++ {
			if (x-start)%len(myIV) == 0 {
				c.block.Encrypt(myIV[:], myIV[:])
			}
			data[x] ^= myIV[(x-start)%len(myIV)]
		}
		start += llength
		remaining -= llength
		llength = nextChunkLen
	}

	c.iv = NextIV(c.iv)
	return data
}

// Encrypt applies the full outbound payload cipher in Voyage/Netty pipeline
// order (ShandaEncrypt followed by MapleAESOFB.Crypt + IV advance) in place
// and returns data.
// Ported from net/encryption/PacketEncoder.java:encode.
func (c *MapleAESOFB) Encrypt(data []byte) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	ShandaEncrypt(data)
	return c.cryptLocked(data)
}

// Decrypt applies the full inbound payload cipher in Voyage/Netty pipeline
// order (MapleAESOFB.Crypt + IV advance followed by ShandaDecrypt) in place
// and returns data.
// Ported from net/encryption/PacketDecoder.java:decode.
func (c *MapleAESOFB) Decrypt(data []byte) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cryptLocked(data)
	return ShandaDecrypt(data)
}

// Header builds the 4-byte Maple packet length header for a payload of the
// given length using the current IV (must be called before Crypt advances IV).
// Ported from net/encryption/MapleAESOFB.java:getPacketHeader.
func (c *MapleAESOFB) Header(length int) [4]byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.headerLocked(length)
}

func (c *MapleAESOFB) headerLocked(length int) [4]byte {
	iiv := uint32(c.iv[3]) | (uint32(c.iv[2]) << 8)
	iiv ^= uint32(c.mapleVersion)
	uLen := uint32(length)
	mlength := ((uLen << 8) & 0xFF00) | (uLen >> 8)
	xoredIV := iiv ^ mlength
	return [4]byte{
		byte((iiv >> 8) & 0xFF),
		byte(iiv & 0xFF),
		byte((xoredIV >> 8) & 0xFF),
		byte(xoredIV & 0xFF),
	}
}

// IsValidHeader verifies whether the first two bytes of header match the
// current IV and protocol version.
// Ported from net/encryption/MapleAESOFB.java:checkPacket and isValidHeader.
func (c *MapleAESOFB) IsValidHeader(header [4]byte) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.checkPacketLocked(header[0], header[1])
}

// IsValidHeaderUint32 verifies a big-endian uint32 packet header (as read by
// Netty's ByteBuf.readInt()).
// Ported from net/encryption/MapleAESOFB.java:isValidHeader(int).
func (c *MapleAESOFB) IsValidHeaderUint32(packetHeader uint32) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.checkPacketLocked(byte(packetHeader>>24), byte(packetHeader>>16))
}

func (c *MapleAESOFB) checkPacketLocked(h0, h1 byte) bool {
	return (h0^c.iv[2]) == byte(c.mapleVersion>>8) &&
		(h1^c.iv[3]) == byte(c.mapleVersion)
}

// ParseHeader validates a 4-byte packet header against the current IV and
// protocol version and returns the decoded payload length.
// Combines net/encryption/MapleAESOFB.java:isValidHeader and
// net/encryption/PacketDecoder.java:decodePacketLength.
func (c *MapleAESOFB) ParseHeader(header [4]byte) (int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.checkPacketLocked(header[0], header[1]) {
		return 0, false
	}
	return PacketLength(header), true
}

// PacketLength decodes the payload length from a 4-byte packet header.
// Ported from net/encryption/PacketDecoder.java:decodePacketLength(byte[]).
func PacketLength(header [4]byte) int {
	return (int(header[1]^header[3]) << 8) | int(header[0]^header[2])
}

// PacketLengthUint32 decodes the payload length from a big-endian uint32
// packet header (matching Netty ByteBuf.readInt()).
// Ported from net/encryption/MapleAESOFB.java:getPacketLength(int) and
// net/encryption/PacketDecoder.java:decodePacketLength(int).
func PacketLengthUint32(packetHeader uint32) int {
	packetLength := (packetHeader >> 16) ^ (packetHeader & 0xFFFF)
	packetLength = ((packetLength << 8) & 0xFF00) | ((packetLength >> 8) & 0xFF)
	return int(packetLength)
}

// EncodePacket atomically produces a framed, encrypted wire packet
// ([4-byte header || AES(Shanda(payload))]) without mutating payload.
// Ported from net/encryption/PacketEncoder.java:encode.
func (c *MapleAESOFB) EncodePacket(payload []byte) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()

	hdr := c.headerLocked(len(payload))
	out := make([]byte, 4+len(payload))
	copy(out[:4], hdr[:])
	copy(out[4:], payload)

	ShandaEncrypt(out[4:])
	c.cryptLocked(out[4:])
	return out
}

// DecodePacket atomically validates the 4-byte header, decrypts the payload
// (AES followed by ShandaDecrypt), advances the IV, and returns a fresh slice
// containing the decrypted payload.
// Ported from net/encryption/PacketDecoder.java:decode.
func (c *MapleAESOFB) DecodePacket(frame []byte) ([]byte, error) {
	if len(frame) < 4 {
		return nil, ErrTruncatedPacket
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	var hdr [4]byte
	copy(hdr[:], frame[:4])
	if !c.checkPacketLocked(hdr[0], hdr[1]) {
		return nil, ErrInvalidHeader
	}

	n := PacketLength(hdr)
	if len(frame) < 4+n {
		return nil, ErrTruncatedPacket
	}

	payload := make([]byte, n)
	copy(payload, frame[4:4+n])
	c.cryptLocked(payload)
	ShandaDecrypt(payload)
	return payload, nil
}

// NextIV computes the next 4-byte session IV from oldIV.
// Ported from net/encryption/MapleAESOFB.java:getNewIv.
func NextIV(oldIV [4]byte) [4]byte {
	in := [4]byte{0xF2, 0x53, 0x50, 0xC6}
	for x := 0; x < 4; x++ {
		morphIV(oldIV[x], &in)
	}
	return in
}

// morphIV mixes one byte of the previous IV into the 4-byte accumulator.
// Ported from net/encryption/MapleAESOFB.java:funnyShit.
func morphIV(inputByte byte, in *[4]byte) {
	elina := in[1]
	anna := inputByte
	moritz := funnyBytes[elina]
	moritz -= inputByte
	in[0] += moritz
	moritz = in[2]
	moritz ^= funnyBytes[anna]
	elina -= moritz
	in[1] = elina
	elina = in[3]
	moritz = elina
	elina -= in[0]
	moritz = funnyBytes[moritz]
	moritz += inputByte
	moritz ^= in[2]
	in[2] = moritz
	elina += funnyBytes[anna]
	in[3] = elina

	merry := uint32(in[0]) |
		(uint32(in[1]) << 8) |
		(uint32(in[2]) << 16) |
		(uint32(in[3]) << 24)
	retValue := (merry >> 0x1D) | (merry << 3)
	in[0] = byte(retValue & 0xFF)
	in[1] = byte((retValue >> 8) & 0xFF)
	in[2] = byte((retValue >> 16) & 0xFF)
	in[3] = byte((retValue >> 24) & 0xFF)
}

// ClientCiphers holds the directional MapleAESOFB pair for a single connection.
// Ported from net/encryption/ClientCyphers.java.
type ClientCiphers struct {
	Send *MapleAESOFB
	Recv *MapleAESOFB
}

// NewClientCiphers creates the server-side cipher pair for a client session:
// Send uses (0xFFFF - version) and Recv uses version.
// Ported from net/encryption/ClientCyphers.java:of.
func NewClientCiphers(sendIV, recvIV [4]byte, version uint16) *ClientCiphers {
	return &ClientCiphers{
		Send: NewMapleAESOFB(sendIV, 0xFFFF-version),
		Recv: NewMapleAESOFB(recvIV, version),
	}
}

// NewPeerCiphers creates the client-side mirror of NewClientCiphers for the
// same (sendIV, recvIV, version) handshake: client Send matches server Recv,
// and client Recv matches server Send.
func NewPeerCiphers(sendIV, recvIV [4]byte, version uint16) *ClientCiphers {
	return &ClientCiphers{
		Send: NewMapleAESOFB(recvIV, version),
		Recv: NewMapleAESOFB(sendIV, 0xFFFF-version),
	}
}
