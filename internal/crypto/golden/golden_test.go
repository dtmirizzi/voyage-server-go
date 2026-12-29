package golden_test

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/crypto"
)

func mustDecodeHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("hex.DecodeString(%q): %v", s, err)
	}
	return b
}

func mustDecodeIV(t *testing.T, s string) [4]byte {
	t.Helper()
	b := mustDecodeHex(t, s)
	if len(b) != 4 {
		t.Fatalf("IV %q decoded to %d bytes, want 4", s, len(b))
	}
	var iv [4]byte
	copy(iv[:], b)
	return iv
}

func mustDecodeHeader(t *testing.T, s string) [4]byte {
	t.Helper()
	b := mustDecodeHex(t, s)
	if len(b) != 4 {
		t.Fatalf("header %q decoded to %d bytes, want 4", s, len(b))
	}
	var hdr [4]byte
	copy(hdr[:], b)
	return hdr
}

func loadJSON(t *testing.T, name string, dst any) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read testdata/%s: %v", name, err)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		t.Fatalf("unmarshal testdata/%s: %v", name, err)
	}
}

func TestGoldenShanda(t *testing.T) {
	var file struct {
		Ops []struct {
			Op            string `json:"op"`
			Length        int    `json:"length"`
			InputHex      string `json:"input_hex"`
			OutputHex     string `json:"output_hex"`
			DecryptRawHex string `json:"decrypt_raw_hex"`
		} `json:"ops"`
	}
	loadJSON(t, "shanda.json", &file)
	if len(file.Ops) == 0 {
		t.Fatal("shanda.json has no vectors")
	}

	for _, tc := range file.Ops {
		in := mustDecodeHex(t, tc.InputHex)
		wantEnc := mustDecodeHex(t, tc.OutputHex)
		wantDecRaw := mustDecodeHex(t, tc.DecryptRawHex)

		if len(in) != tc.Length {
			t.Fatalf("len=%d: input_hex decoded to %d bytes", tc.Length, len(in))
		}

		gotEnc := crypto.ShandaEncrypt(append([]byte(nil), in...))
		if !bytes.Equal(gotEnc, wantEnc) {
			t.Fatalf("ShandaEncrypt(len=%d) mismatch:\ngot:  %x\nwant: %x", tc.Length, gotEnc, wantEnc)
		}

		gotDec := crypto.ShandaDecrypt(append([]byte(nil), wantEnc...))
		if !bytes.Equal(gotDec, in) {
			t.Fatalf("ShandaDecrypt(enc, len=%d) mismatch:\ngot:  %x\nwant: %x", tc.Length, gotDec, in)
		}

		gotDecRaw := crypto.ShandaDecrypt(append([]byte(nil), in...))
		if !bytes.Equal(gotDecRaw, wantDecRaw) {
			t.Fatalf("ShandaDecrypt(raw, len=%d) mismatch:\ngot:  %x\nwant: %x", tc.Length, gotDecRaw, wantDecRaw)
		}
	}
}

func TestGoldenIVChain(t *testing.T) {
	var file struct {
		Chains []struct {
			IVIn  string   `json:"iv_in"`
			Steps []string `json:"steps"`
			IVOut string   `json:"iv_out"`
		} `json:"chains"`
	}
	loadJSON(t, "iv_chain.json", &file)
	if len(file.Chains) == 0 {
		t.Fatal("iv_chain.json has no chains")
	}

	for ci, chain := range file.Chains {
		cur := mustDecodeIV(t, chain.IVIn)
		for step, wantHex := range chain.Steps {
			want := mustDecodeIV(t, wantHex)
			cur = crypto.NextIV(cur)
			if cur != want {
				t.Fatalf("chain=%d step=%d: NextIV = %x, want %x", ci, step, cur, want)
			}
		}
		wantFinal := mustDecodeIV(t, chain.IVOut)
		if cur != wantFinal {
			t.Fatalf("chain=%d final IV = %x, want %x", ci, cur, wantFinal)
		}
	}
}

func TestGoldenAESCryptAndHeaders(t *testing.T) {
	var file struct {
		Vectors []struct {
			Version   uint16 `json:"version"`
			Length    int    `json:"length"`
			IVIn      string `json:"iv_in"`
			IVOut     string `json:"iv_out"`
			HeaderHex string `json:"header_hex"`
			InputHex  string `json:"input_hex"`
			OutputHex string `json:"output_hex"`
		} `json:"vectors"`
	}
	loadJSON(t, "aes_crypt.json", &file)
	if len(file.Vectors) == 0 {
		t.Fatal("aes_crypt.json has no vectors")
	}

	for i, tc := range file.Vectors {
		ivIn := mustDecodeIV(t, tc.IVIn)
		ivOut := mustDecodeIV(t, tc.IVOut)
		wantHdr := mustDecodeHeader(t, tc.HeaderHex)
		in := mustDecodeHex(t, tc.InputHex)
		wantOut := mustDecodeHex(t, tc.OutputHex)

		c := crypto.NewMapleAESOFB(ivIn, tc.Version)
		if c.IV() != ivIn {
			t.Fatalf("vec=%d: initial IV = %x, want %x", i, c.IV(), ivIn)
		}

		gotHdr := c.Header(tc.Length)
		if gotHdr != wantHdr {
			t.Fatalf("vec=%d (ver=%d len=%d iv=%x): Header = %x, want %x",
				i, tc.Version, tc.Length, ivIn, gotHdr, wantHdr)
		}
		if !c.IsValidHeader(wantHdr) {
			t.Fatalf("vec=%d: IsValidHeader(%x) = false, want true", i, wantHdr)
		}
		hdr32 := binary.BigEndian.Uint32(wantHdr[:])
		if !c.IsValidHeaderUint32(hdr32) {
			t.Fatalf("vec=%d: IsValidHeaderUint32(0x%08x) = false, want true", i, hdr32)
		}
		if gotLen, ok := c.ParseHeader(wantHdr); !ok || gotLen != tc.Length {
			t.Fatalf("vec=%d: ParseHeader(%x) = (%d, %v), want (%d, true)", i, wantHdr, gotLen, ok, tc.Length)
		}
		if gotLen := crypto.PacketLengthUint32(hdr32); gotLen != tc.Length {
			t.Fatalf("vec=%d: PacketLengthUint32 = %d, want %d", i, gotLen, tc.Length)
		}

		gotOut := c.Crypt(append([]byte(nil), in...))
		if !bytes.Equal(gotOut, wantOut) {
			t.Fatalf("vec=%d (ver=%d len=%d iv=%x): Crypt mismatch", i, tc.Version, tc.Length, ivIn)
		}
		if c.IV() != ivOut {
			t.Fatalf("vec=%d (ver=%d len=%d): IV after Crypt = %x, want %x", i, tc.Version, tc.Length, c.IV(), ivOut)
		}
	}
}

func TestGoldenNettyPipelineSessions(t *testing.T) {
	var file struct {
		Sessions []struct {
			Version uint16 `json:"version"`
			IVIn    string `json:"iv_in"`
			IVOut   string `json:"iv_out"`
			Ops     []struct {
				Op        string `json:"op"`
				Length    int    `json:"length"`
				IVIn      string `json:"iv_in"`
				IVOut     string `json:"iv_out"`
				HeaderHex string `json:"header_hex"`
				InputHex  string `json:"input_hex"`
				ShandaHex string `json:"shanda_hex"`
				OutputHex string `json:"output_hex"`
				FrameHex  string `json:"frame_hex"`
			} `json:"ops"`
		} `json:"sessions"`
	}
	loadJSON(t, "pipeline.json", &file)
	if len(file.Sessions) == 0 {
		t.Fatal("pipeline.json has no sessions")
	}

	for si, sess := range file.Sessions {
		sessIVIn := mustDecodeIV(t, sess.IVIn)
		sessIVOut := mustDecodeIV(t, sess.IVOut)

		sender := crypto.NewMapleAESOFB(sessIVIn, sess.Version)
		receiver := crypto.NewMapleAESOFB(sessIVIn, sess.Version)
		unframedSender := crypto.NewMapleAESOFB(sessIVIn, sess.Version)
		unframedReceiver := crypto.NewMapleAESOFB(sessIVIn, sess.Version)

		for oi, op := range sess.Ops {
			opIVIn := mustDecodeIV(t, op.IVIn)
			opIVOut := mustDecodeIV(t, op.IVOut)
			wantHdr := mustDecodeHeader(t, op.HeaderHex)
			input := mustDecodeHex(t, op.InputHex)
			wantShanda := mustDecodeHex(t, op.ShandaHex)
			wantPayload := mustDecodeHex(t, op.OutputHex)
			wantFrame := mustDecodeHex(t, op.FrameHex)

			if sender.IV() != opIVIn || receiver.IV() != opIVIn {
				t.Fatalf("sess=%d op=%d: IV before op = (send:%x recv:%x), want %x",
					si, oi, sender.IV(), receiver.IV(), opIVIn)
			}

			// Verify intermediate Shanda step matches Java exactly.
			gotShanda := crypto.ShandaEncrypt(append([]byte(nil), input...))
			if !bytes.Equal(gotShanda, wantShanda) {
				t.Fatalf("sess=%d op=%d (len=%d): Shanda step mismatch", si, oi, op.Length)
			}

			// Verify framed EncodePacket matches Java PacketEncoder byte-for-byte.
			gotFrame := sender.EncodePacket(input)
			if !bytes.Equal(gotFrame[:4], wantHdr[:]) {
				t.Fatalf("sess=%d op=%d (len=%d): frame header = %x, want %x",
					si, oi, op.Length, gotFrame[:4], wantHdr)
			}
			if !bytes.Equal(gotFrame[4:], wantPayload) {
				t.Fatalf("sess=%d op=%d (len=%d): frame payload mismatch", si, oi, op.Length)
			}
			if !bytes.Equal(gotFrame, wantFrame) {
				t.Fatalf("sess=%d op=%d (len=%d): full frame mismatch", si, oi, op.Length)
			}
			if sender.IV() != opIVOut {
				t.Fatalf("sess=%d op=%d: sender IV after EncodePacket = %x, want %x",
					si, oi, sender.IV(), opIVOut)
			}

			// Verify DecodePacket against Java's exact wire frame.
			gotPlain, err := receiver.DecodePacket(wantFrame)
			if err != nil {
				t.Fatalf("sess=%d op=%d (len=%d): DecodePacket(java frame) error: %v",
					si, oi, op.Length, err)
			}
			if !bytes.Equal(gotPlain, input) {
				t.Fatalf("sess=%d op=%d (len=%d): DecodePacket plaintext mismatch", si, oi, op.Length)
			}
			if receiver.IV() != opIVOut {
				t.Fatalf("sess=%d op=%d: receiver IV after DecodePacket = %x, want %x",
					si, oi, receiver.IV(), opIVOut)
			}

			// Verify unframed Encrypt/Decrypt methods match Java payload & IV too.
			gotEnc := unframedSender.Encrypt(append([]byte(nil), input...))
			if !bytes.Equal(gotEnc, wantPayload) {
				t.Fatalf("sess=%d op=%d (len=%d): Encrypt mismatch", si, oi, op.Length)
			}
			if unframedSender.IV() != opIVOut {
				t.Fatalf("sess=%d op=%d: unframedSender IV = %x, want %x",
					si, oi, unframedSender.IV(), opIVOut)
			}
			gotDec := unframedReceiver.Decrypt(append([]byte(nil), wantPayload...))
			if !bytes.Equal(gotDec, input) {
				t.Fatalf("sess=%d op=%d (len=%d): Decrypt mismatch", si, oi, op.Length)
			}
			if unframedReceiver.IV() != opIVOut {
				t.Fatalf("sess=%d op=%d: unframedReceiver IV = %x, want %x",
					si, oi, unframedReceiver.IV(), opIVOut)
			}
		}

		if sender.IV() != sessIVOut || receiver.IV() != sessIVOut {
			t.Fatalf("sess=%d: final IV = (send:%x recv:%x), want %x",
				si, sender.IV(), receiver.IV(), sessIVOut)
		}
	}
}
