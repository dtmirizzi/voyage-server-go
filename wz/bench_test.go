package wz

import (
	"os"
	"path/filepath"
	"testing"
)

func stagingDir() string {
	if d := os.Getenv("WZ_STAGING_DIR"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Downloads", "wz83-staging")
}

func BenchmarkReadBase(b *testing.B) {
	b.ReportAllocs()
	stg := stagingDir()
	path := filepath.Join(stg, "Base.wz")
	if _, err := os.Stat(path); err != nil {
		b.Skipf("Base.wz not available: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		b.Fatalf("ReadFile: %v", err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = Read(data)
	}
}

func BenchmarkReadTamingMob(b *testing.B) {
	b.ReportAllocs()
	stg := stagingDir()
	path := filepath.Join(stg, "TamingMob.wz")
	if _, err := os.Stat(path); err != nil {
		b.Skipf("TamingMob.wz not available: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		b.Fatalf("ReadFile: %v", err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = Read(data)
	}
}

func BenchmarkWrite(b *testing.B) {
	b.ReportAllocs()
	f := buildSyntheticFile()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = Write(f)
	}
}

func BenchmarkWriteReadRoundTrip(b *testing.B) {
	b.ReportAllocs()
	f := buildSyntheticFile()
	raw, err := Write(f)
	if err != nil {
		b.Fatalf("Write: %v", err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = Read(raw)
	}
}

func BenchmarkInflateCanvas(b *testing.B) {
	b.ReportAllocs()
	// Build a canvas with compressed data
	img := makeTestImage(32, 32)
	px, err := EncodePixels(img, FormatBGRA8888)
	if err != nil {
		b.Fatal(err)
	}
	compressed, err := DeflateCanvas(px)
	if err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = InflateCanvas(compressed, 32, 32, FormatBGRA8888)
	}
}

func BenchmarkDecodePixelsBGRA8888(b *testing.B) {
	b.ReportAllocs()
	w, h := 32, 32
	px := make([]byte, w*h*4)
	for i := range px {
		px[i] = byte(i)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = DecodePixels(int32(w), int32(h), FormatBGRA8888, px)
	}
}

func BenchmarkDecodePixelsRGB565(b *testing.B) {
	b.ReportAllocs()
	w, h := 32, 32
	px := make([]byte, w*h*2)
	for i := range px {
		px[i] = byte(i)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = DecodePixels(int32(w), int32(h), FormatRGB565, px)
	}
}

func BenchmarkEncodePixelsBGRA8888(b *testing.B) {
	b.ReportAllocs()
	img := makeTestImage(32, 32)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = EncodePixels(img, FormatBGRA8888)
	}
}

func BenchmarkEncodePixelsRGB565(b *testing.B) {
	b.ReportAllocs()
	img := makeTestImage(32, 32)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = EncodePixels(img, FormatRGB565)
	}
}

func BenchmarkEqual(b *testing.B) {
	b.ReportAllocs()
	a := buildSyntheticFile()
	raw, err := Write(a)
	if err != nil {
		b.Fatal(err)
	}
	b2, err := Read(raw)
	if err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = Equal(a, b2)
	}
}