package channel

import (
	"bufio"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"io"
)

// clientKeyMagic starts the Voyage client's key: the magic, a 2-byte little-endian
// length and the key, sent by the web client's relay as soon as it connects.
// Port of net/netty/ClientKeyHandler.java MAGIC.
const clientKeyMagic = "VOYAGEKEY"

var (
	errNoClientKey    = errors.New("no key")
	errWrongClientKey = errors.New("a wrong key")
)

// readClientKey takes a client key off the stream. found is false, and nothing is
// consumed, as soon as what came differs from the magic.
// Port of net/netty/ClientKeyHandler.java decode.
func readClientKey(r *bufio.Reader) (key []byte, found bool, err error) {
	for i := range len(clientKeyMagic) {
		b, err := r.Peek(i + 1)
		if err != nil {
			return nil, false, err
		}
		if b[i] != clientKeyMagic[i] {
			return nil, false, nil
		}
	}
	head := make([]byte, len(clientKeyMagic)+2)
	if _, err := io.ReadFull(r, head); err != nil {
		return nil, false, err
	}
	key = make([]byte, binary.LittleEndian.Uint16(head[len(clientKeyMagic):]))
	if _, err := io.ReadFull(r, key); err != nil {
		return nil, false, err
	}
	return key, true, nil
}

// checkClientKey reads the key that must come first and compares it. An empty wanted
// key refuses everyone. Port of net/netty/ClientKeyHandler.java decode and keyMatches.
func checkClientKey(r *bufio.Reader, want string) error {
	key, found, err := readClientKey(r)
	if err != nil {
		return err
	}
	if !found {
		return errNoClientKey
	}
	if want == "" || subtle.ConstantTimeCompare(key, []byte(want)) != 1 {
		return errWrongClientKey
	}
	return nil
}
