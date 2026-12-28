package crypto

import (
	"crypto/rand"
	"fmt"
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

		b.Run(fmt.Sprintf("payload=%dB", size), func(b *testing.B) {
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				// Encode: ShandaEncrypt + AES
				enc := make([]byte, size)
				copy(enc, payload)
				ciphers.Send.Encrypt(enc)

				// Decode: AES + ShandaDecrypt
				dec := make([]byte, size)
				copy(dec, enc)
				ciphers.Recv.Decrypt(dec)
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
		c := NewMapleAESOFB(GenerateSendIV(), DefaultVersion)

		b.Run(fmt.Sprintf("payload=%dB", size), func(b *testing.B) {
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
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

		b.Run(fmt.Sprintf("payload=%dB", size), func(b *testing.B) {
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
		recvIV := GenerateRecvIV()
		c := NewMapleAESOFB(recvIV, DefaultVersion)
		frame := c.EncodePacket(payload)

		b.Run(fmt.Sprintf("payload=%dB", size), func(b *testing.B) {
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				// DecodePacket advances the IV, so each iteration needs a
				// fresh decryptor at the frame's original IV; otherwise every
				// iteration after the first measures the error path.
				d := NewMapleAESOFB(recvIV, DefaultVersion)
				_, _ = d.DecodePacket(frame)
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

		b.Run(fmt.Sprintf("payload=%dB", size), func(b *testing.B) {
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

		b.Run(fmt.Sprintf("payload=%dB", size), func(b *testing.B) {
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
