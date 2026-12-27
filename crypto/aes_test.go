package crypto

import (
	"bytes"
	"crypto/aes"
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"sync"
	"testing"
)

func TestFunnyBytesIsPermutation(t *testing.T) {
	var seen [256]bool
	for i, b := range funnyBytes {
		if seen[b] {
			t.Fatalf("duplicate byte 0x%02X in funnyBytes at index %d", b, i)
		}
		seen[b] = true
	}
}

func TestGenerateIVPrefixes(t *testing.T) {
	send := GenerateSendIV()
	if send[0] != 82 || send[1] != 48 || send[2] != 120 {
		t.Fatalf("GenerateSendIV prefix = %v, want [82 48 120]", send[:3])
	}
	recv := GenerateRecvIV()
	if recv[0] != 70 || recv[1] != 114 || recv[2] != 122 {
		t.Fatalf("GenerateRecvIV prefix = %v, want [70 114 122]", recv[:3])
	}
}

func TestMapleAESOFBString(t *testing.T) {
	c := NewMapleAESOFB([4]byte{0x52, 0x30, 0x78, 0x0A}, DefaultVersion)
	if got, want := c.String(), "IV: 52 30 78 0A"; got != want {
		t.Fatalf("String() = %q, want %q", got, want)
	}
}

func TestHeaderRoundTripAndValidation(t *testing.T) {
	iv := [4]byte{0x46, 0x72, 0x7A, 0x15}
	versions := []uint16{DefaultVersion, 0xFFFF - DefaultVersion, 0, 1, 0x1234, 0xFFFF}
	lengths := []int{0, 1, 2, 15, 16, 17, 255, 256, 257, 1456, 1457, 4096, 65535}

	for _, ver := range versions {
		c := NewMapleAESOFB(iv, ver)
		for _, n := range lengths {
			hdr := c.Header(n)
			if !c.IsValidHeader(hdr) {
				t.Fatalf("ver=%d len=%d: IsValidHeader(%X) = false, want true", ver, n, hdr)
			}
			hdr32 := binary.BigEndian.Uint32(hdr[:])
			if !c.IsValidHeaderUint32(hdr32) {
				t.Fatalf("ver=%d len=%d: IsValidHeaderUint32(0x%08X) = false, want true", ver, n, hdr32)
			}
			if got := PacketLength(hdr); got != n {
				t.Fatalf("ver=%d len=%d: PacketLength(%X) = %d, want %d", ver, n, hdr, got, n)
			}
			if got := PacketLengthUint32(hdr32); got != n {
				t.Fatalf("ver=%d len=%d: PacketLengthUint32(0x%08X) = %d, want %d", ver, n, hdr32, got, n)
			}
			gotLen, ok := c.ParseHeader(hdr)
			if !ok || gotLen != n {
				t.Fatalf("ver=%d len=%d: ParseHeader(%X) = (%d, %v), want (%d, true)", ver, n, hdr, gotLen, ok, n)
			}

			// Corrupting either of the first two bytes must fail validation.
			bad0 := hdr
			bad0[0] ^= 0x01
			if c.IsValidHeader(bad0) {
				t.Fatalf("ver=%d len=%d: corrupted header[0] accepted", ver, n)
			}
			if _, ok := c.ParseHeader(bad0); ok {
				t.Fatalf("ver=%d len=%d: ParseHeader accepted corrupted header[0]", ver, n)
			}

			bad1 := hdr
			bad1[1] ^= 0x80
			if c.IsValidHeader(bad1) {
				t.Fatalf("ver=%d len=%d: corrupted header[1] accepted", ver, n)
			}
		}
	}
}

func TestHeaderExactMasking(t *testing.T) {
	// Verify exact bit layout against MapleAESOFB.getPacketHeader:
	// iv = [0x46, 0x72, 0x7A, 0x15], version = 83 (0x0053) -> swapped = 0x5300
	// iiv = 0x7A15 ^ 0x5300 = 0x2915
	// length = 0x0102 (258) -> mlength = 0x0201
	// xoredIV = 0x2915 ^ 0x0201 = 0x2B14
	// header = [0x29, 0x15, 0x2B, 0x14]
	c := NewMapleAESOFB([4]byte{0x46, 0x72, 0x7A, 0x15}, 83)
	got := c.Header(0x0102)
	want := [4]byte{0x29, 0x15, 0x2B, 0x14}
	if got != want {
		t.Fatalf("Header(0x0102) = %X, want %X", got, want)
	}

	// Server->client direction: version = 0xFFFF - 83 = 0xFFAC -> swapped = 0xACFF
	// iv = [0x52, 0x30, 0x78, 0xAB]
	// iiv = 0x78AB ^ 0xACFF = 0xD454
	// length = 0x0010 (16) -> mlength = 0x1000
	// xoredIV = 0xD454 ^ 0x1000 = 0xC454
	// header = [0xD4, 0x54, 0xC4, 0x54]
	sc := NewMapleAESOFB([4]byte{0x52, 0x30, 0x78, 0xAB}, 0xFFFF-83)
	gotS := sc.Header(0x0010)
	wantS := [4]byte{0xD4, 0x54, 0xC4, 0x54}
	if gotS != wantS {
		t.Fatalf("server Header(0x0010) = %X, want %X", gotS, wantS)
	}
}

func TestFullPipelineRoundTripLengths1To257AndLarge(t *testing.T) {
	rng := rand.New(rand.NewPCG(42, 99))
	sendIV := [4]byte{82, 48, 120, 0x33}
	recvIV := [4]byte{70, 114, 122, 0x77}

	server := NewClientCiphers(sendIV, recvIV, DefaultVersion)
	client := NewPeerCiphers(sendIV, recvIV, DefaultVersion)

	// Test all lengths 1..257, plus chunk boundaries around 0x5B0 (1456) and
	// 0x5B0 + 0x5B4 (2916) to verify Maple's multi-chunk OFB restart behavior.
	lengths := make([]int, 0, 270)
	for n := 1; n <= 257; n++ {
		lengths = append(lengths, n)
	}
	lengths = append(lengths, 1455, 1456, 1457, 1472, 2915, 2916, 2917, 4500)

	for _, n := range lengths {
		plain := make([]byte, n)
		for i := range plain {
			plain[i] = byte(rng.UintN(256))
		}

		// Server -> Client (framed EncodePacket / DecodePacket)
		wireS2C := server.Send.EncodePacket(plain)
		if len(wireS2C) != 4+n {
			t.Fatalf("len=%d: S->C wire len = %d, want %d", n, len(wireS2C), 4+n)
		}
		gotS2C, err := client.Recv.DecodePacket(wireS2C)
		if err != nil {
			t.Fatalf("len=%d: S->C DecodePacket error: %v", n, err)
		}
		if !bytes.Equal(gotS2C, plain) {
			t.Fatalf("len=%d: S->C round-trip mismatch", n)
		}

		// Client -> Server (unframed Encrypt / Decrypt in netty order)
		buf := append([]byte(nil), plain...)
		client.Send.Encrypt(buf)
		if bytes.Equal(buf, plain) {
			t.Fatalf("len=%d: C->S ciphertext equals plaintext", n)
		}
		server.Recv.Decrypt(buf)
		if !bytes.Equal(buf, plain) {
			t.Fatalf("len=%d: C->S round-trip mismatch", n)
		}
	}
}

func TestIVAdvancementProducesDifferentCiphertext(t *testing.T) {
	iv := [4]byte{82, 48, 120, 0x5A}
	sender := NewMapleAESOFB(iv, 0xFFFF-DefaultVersion)
	receiver := NewMapleAESOFB(iv, 0xFFFF-DefaultVersion)

	plain := []byte("hello maple world! 0123456789abcdef")

	iv0 := sender.IV()
	ct1 := sender.EncodePacket(plain)
	iv1 := sender.IV()
	if iv1 == iv0 {
		t.Fatalf("IV did not advance after first encryption: %X", iv1)
	}

	ct2 := sender.EncodePacket(plain)
	iv2 := sender.IV()
	if iv2 == iv1 || iv2 == iv0 {
		t.Fatalf("IV did not advance after second encryption: %X", iv2)
	}

	if bytes.Equal(ct1, ct2) {
		t.Fatal("encrypting identical plaintext twice produced identical wire packets")
	}
	if bytes.Equal(ct1[4:], ct2[4:]) {
		t.Fatal("encrypting identical plaintext twice produced identical ciphertext payloads")
	}

	// Receiver decrypts packet 1, advancing its IV, then decrypts packet 2.
	pt1, err := receiver.DecodePacket(ct1)
	if err != nil {
		t.Fatalf("DecodePacket(ct1) failed: %v", err)
	}
	if !bytes.Equal(pt1, plain) {
		t.Fatalf("pt1 mismatch: got %q, want %q", pt1, plain)
	}
	if receiver.IV() != iv1 {
		t.Fatalf("receiver IV after ct1 = %X, want %X", receiver.IV(), iv1)
	}

	pt2, err := receiver.DecodePacket(ct2)
	if err != nil {
		t.Fatalf("DecodePacket(ct2) failed: %v", err)
	}
	if !bytes.Equal(pt2, plain) {
		t.Fatalf("pt2 mismatch: got %q, want %q", pt2, plain)
	}
	if receiver.IV() != iv2 {
		t.Fatalf("receiver IV after ct2 = %X, want %X", receiver.IV(), iv2)
	}
}

func TestRawCryptEmptyAdvancesIV(t *testing.T) {
	iv := [4]byte{0x01, 0x02, 0x03, 0x04}
	c := NewMapleAESOFB(iv, DefaultVersion)
	c.Crypt(nil)
	if got, want := c.IV(), NextIV(iv); got != want {
		t.Fatalf("IV after empty Crypt = %X, want %X", got, want)
	}
}

func TestDecodePacketErrors(t *testing.T) {
	iv := [4]byte{0x46, 0x72, 0x7A, 0x99}
	sender := NewMapleAESOFB(iv, DefaultVersion)
	receiver := NewMapleAESOFB(iv, DefaultVersion)

	if _, err := receiver.DecodePacket([]byte{0x01, 0x02}); !errors.Is(err, ErrTruncatedPacket) {
		t.Fatalf("short frame err = %v, want ErrTruncatedPacket", err)
	}

	wire := sender.EncodePacket([]byte("secret"))

	// Truncated body must fail and NOT advance receiver IV.
	if _, err := receiver.DecodePacket(wire[:len(wire)-1]); !errors.Is(err, ErrTruncatedPacket) {
		t.Fatalf("truncated body err = %v, want ErrTruncatedPacket", err)
	}
	if receiver.IV() != iv {
		t.Fatal("receiver IV advanced on truncated packet error")
	}

	// Corrupted header must fail and NOT advance receiver IV.
	badHdr := append([]byte(nil), wire...)
	badHdr[0] ^= 0xFF
	if _, err := receiver.DecodePacket(badHdr); !errors.Is(err, ErrInvalidHeader) {
		t.Fatalf("bad header err = %v, want ErrInvalidHeader", err)
	}
	if receiver.IV() != iv {
		t.Fatal("receiver IV advanced on invalid header error")
	}

	// Valid wire packet still succeeds because receiver IV was preserved.
	got, err := receiver.DecodePacket(wire)
	if err != nil {
		t.Fatalf("valid packet after errors failed: %v", err)
	}
	if !bytes.Equal(got, []byte("secret")) {
		t.Fatalf("got %q, want %q", got, "secret")
	}
}

func TestMorphIVStepVector(t *testing.T) {
	// Hand-traced single call to MapleAESOFB.funnyShit(0x00, {0xF2, 0x53, 0x50, 0xC6}).
	in := [4]byte{0xF2, 0x53, 0x50, 0xC6}
	morphIV(0x00, &in)
	want := [4]byte{0xFC, 0xB8, 0x14, 0x9F}
	if in != want {
		t.Fatalf("morphIV(0x00, seed) = %X, want %X", in, want)
	}
}

func TestCryptChunkRestartAndOFBChaining(t *testing.T) {
	iv := [4]byte{0x52, 0x30, 0x78, 0x11}
	c := NewMapleAESOFB(iv, DefaultVersion)

	// Encrypting all zeros directly reveals the keystream.
	buf := make([]byte, firstChunkLen+nextChunkLen+16)
	c.Crypt(buf)

	block, err := aes.NewCipher(aesKey[:])
	if err != nil {
		t.Fatalf("aes.NewCipher: %v", err)
	}
	block0 := multiplyIV(iv)
	block.Encrypt(block0[:], block0[:])

	block1 := block0
	block.Encrypt(block1[:], block1[:])

	// First 16 bytes = AES(multiplyIV(iv)), next 16 bytes = AES(block0).
	if !bytes.Equal(buf[0:16], block0[:]) {
		t.Fatalf("keystream block 0 = %X, want %X", buf[0:16], block0)
	}
	if !bytes.Equal(buf[16:32], block1[:]) {
		t.Fatalf("keystream block 1 = %X, want %X", buf[16:32], block1)
	}

	// Chunk 1 restarts OFB at offset 0x5B0 (1456) from multiplyIV(iv).
	if !bytes.Equal(buf[firstChunkLen:firstChunkLen+16], block0[:]) {
		t.Fatalf("chunk 1 restart at 0x%X = %X, want %X", firstChunkLen, buf[firstChunkLen:firstChunkLen+16], block0)
	}

	// Chunk 2 restarts OFB at offset 0x5B0+0x5B4 (2916) from multiplyIV(iv).
	off2 := firstChunkLen + nextChunkLen
	if !bytes.Equal(buf[off2:off2+16], block0[:]) {
		t.Fatalf("chunk 2 restart at 0x%X = %X, want %X", off2, buf[off2:off2+16], block0)
	}
}

func TestMapleAESOFBConcurrentAccess(t *testing.T) {
	c := NewMapleAESOFB(GenerateSendIV(), 0xFFFF-DefaultVersion)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			payload := []byte{byte(id), 1, 2, 3, 4, 5, 6, 7, 8, 9}
			for i := 0; i < 50; i++ {
				_ = c.EncodePacket(payload)
				_ = c.Header(len(payload))
				_ = c.IV()
			}
		}(g)
	}
	wg.Wait()
}
