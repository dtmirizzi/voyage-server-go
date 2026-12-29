package crypto

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

func TestRollLeftRight(t *testing.T) {
	for b := 0; b <= 0xFF; b++ {
		in := byte(b)
		for count := 0; count <= 255; count++ {
			if got := rollRight(rollLeft(in, count), count); got != in {
				t.Fatalf("rollRight(rollLeft(0x%02X, %d), %d) = 0x%02X, want 0x%02X", in, count, count, got, in)
			}
			if got := rollLeft(rollRight(in, count), count); got != in {
				t.Fatalf("rollLeft(rollRight(0x%02X, %d), %d) = 0x%02X, want 0x%02X", in, count, count, got, in)
			}
		}
	}
}

func TestShandaEmpty(t *testing.T) {
	var empty []byte
	if got := ShandaEncrypt(empty); len(got) != 0 {
		t.Fatalf("ShandaEncrypt(nil) len = %d, want 0", len(got))
	}
	if got := ShandaDecrypt(empty); len(got) != 0 {
		t.Fatalf("ShandaDecrypt(nil) len = %d, want 0", len(got))
	}
}

func TestShandaRoundTripLengths(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	// Cover 1..257 (including byte length wrap at 255/256/257) plus larger packets.
	lengths := make([]int, 0, 265)
	for n := 1; n <= 257; n++ {
		lengths = append(lengths, n)
	}
	lengths = append(lengths, 512, 1024, 1456, 1457, 3000)

	for _, n := range lengths {
		orig := make([]byte, n)
		for i := range orig {
			orig[i] = byte(rng.UintN(256))
		}
		buf := append([]byte(nil), orig...)

		enc := ShandaEncrypt(buf)
		if bytes.Equal(enc, orig) {
			t.Fatalf("len=%d: ShandaEncrypt left data unchanged", n)
		}

		dec := ShandaDecrypt(enc)
		if !bytes.Equal(dec, orig) {
			t.Fatalf("len=%d: ShandaDecrypt(ShandaEncrypt(orig)) mismatch", n)
		}
	}
}

func TestShandaSingleByteVector(t *testing.T) {
	// Hand-traced 1-byte input [0x00] through MapleCustomEncryption.encryptData:
	// j=0 (even): cur=0 -> rol3=0 -> +1=1 -> ^0=1 (rem=1) -> ror1=0x80 -> ~0x80=0x7F -> +0x48=0xC7
	// j=1 (odd):  cur=0xC7 -> rol4=0x7C -> +1=0x7D -> ^0=0x7D (rem=0x7D) -> ^0x13=0x6E -> ror3=0xCD
	// j=2 (even): cur=0xCD -> rol3=0x6E -> +1=0x6F -> ^0=0x6F -> ror1=0xB7 -> ~0xB7=0x48 -> +0x48=0x90
	// j=3 (odd):  cur=0x90 -> rol4=0x09 -> +1=0x0A -> ^0=0x0A -> ^0x13=0x19 -> ror3=0x23
	// j=4 (even): cur=0x23 -> rol3=0x19 -> +1=0x1A -> ^0=0x1A -> ror1=0x0D -> ~0x0D=0xF2 -> +0x48=0x3A
	// j=5 (odd):  cur=0x3A -> rol4=0xA3 -> +1=0xA4 -> ^0=0xA4 -> ^0x13=0xB7 -> ror3=0xF6
	in := []byte{0x00}
	got := ShandaEncrypt(in)
	want := []byte{0xF6}
	if !bytes.Equal(got, want) {
		t.Fatalf("ShandaEncrypt([0x00]) = %X, want %X", got, want)
	}
	if dec := ShandaDecrypt(got); !bytes.Equal(dec, []byte{0x00}) {
		t.Fatalf("ShandaDecrypt([0xF6]) = %X, want 00", dec)
	}
}

func TestShandaDiffusion(t *testing.T) {
	// Flipping a single bit should alter the entire ciphertext across 6 alternating rounds.
	a := bytes.Repeat([]byte{0x42}, 32)
	b := append([]byte(nil), a...)
	b[0] ^= 0x01

	ShandaEncrypt(a)
	ShandaEncrypt(b)
	if bytes.Equal(a, b) {
		t.Fatal("expected distinct ciphertexts for inputs differing by 1 bit")
	}
}
