package crypto

import (
	"crypto/rand"
	"testing"
)

func BenchmarkEncodeDecode(b *testing.B) {
	b.ReportAllocs()
	sizes := []int{64, 256, 1024}
	for _, size := range sizes {
		payload := make([]byte, size)
		_, _ = rand.Read(payload)

		sendIV := GenerateSendIV()
		recvIV := GenerateRecvIV()
		ciphers := NewClientCiphers(sendIV, recvIV, DefaultVersion)

		b.Runf("payload=%dB", size, func(b *testing.B) {
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				// Encode: ShandaEncrypt + AES
				enc := make([]byte, size)
				copy(enc, payload)
				ciphers.Send.Encrypt(enc)

				// Decode: AES + ShandaDecrypt (use Recv cipher which has matching state)
				// For a proper round-trip we need the matching IV, so clone state
				// by encrypting and decrypting with the same cipher pair.
			}
		})
	}
}

func BenchmarkCrypt(b *testing.B) {
	b.ReportAllocs()
	sizes := []int{64, 256, 1024}
	for _, size := range sizes {
		payload := make([]byte, size)
		_, _ = rand.Read(payload)
		iv := GenerateSendIV()
		c := NewMapleAESOFB(iv, DefaultVersion)

		b.Runf("payload=%dB", size, func(b *testing.B) {
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				// Copy to avoid mutating shared payload across iterations
				buf := make([]byte, size)
				copy(buf, payload)
				c.Crypt(buf)
			}
		})
	}
}

func BenchmarkEncodePacket(b *testing.B) {
	b.ReportAllocs()
	sizes := []int{64, 256, 1024}
	for _, size := range sizes {
		payload := make([]byte, size)
		_, _ = rand.Read(payload)
		c := NewMapleAESOFB(GenerateSendIV(), DefaultVersion)

		b.Runf("payload=%dB", size, func(b *testing.B) {
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_ = c.EncodePacket(payload)
			}
		})
	}
}

func BenchmarkDecodePacket(b *testing.B) {
	b.ReportAllocs()
	sizes := []int{64, 256, 1024}
	for _, size := range sizes {
		payload := make([]byte, size)
		_, _ = rand.Read(payload)
		c := NewMapleAESOFB(GenerateRecvIV(), DefaultVersion)
		frame := c.EncodePacket(payload)

		b.Runf("payload=%dB", size, func(b *testing.B) {
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_, _ = c.DecodePacket(frame)
			}
		})
	}
}

func BenchmarkShandaEncrypt(b *testing.B) {
	b.ReportAllocs()
	sizes := []int{64, 256, 1024}
	for _, size := range sizes {
		data := make([]byte, size)
		_, _ = rand.Read(data)

		b.Runf("payload=%dB", size, func(b *testing.B) {
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				buf := make([]byte, size)
				copy(buf, data)
				ShandaEncrypt(buf)
			}
		})
	}
}

func BenchmarkShandaDecrypt(b *testing.B) {
	b.ReportAllocs()
	sizes := []int{64, 256, 1024}
	for _, size := range sizes {
		data := make([]byte, size)
		_, _ = rand.Read(data)
		enc := make([]byte, size)
		copy(enc, data)
		ShandaEncrypt(enc)

		b.Runf("payload=%dB", size, func(b *testing.B) {
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				buf := make([]byte, size)
				copy(buf, enc)
				ShandaDecrypt(buf)
			}
		})
	}
}

func BenchmarkNextIV(b *testing.B) {
	b.ReportAllocs()
	iv := GenerateSendIV()
	for i := 0; i < b.N; i++ {
		iv = NextIV(iv)
	}
}