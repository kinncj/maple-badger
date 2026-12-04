// Package link is the authenticated, encrypted byte channel between the
// companion and a paired badge. Wi-Fi (TCP) and Bluetooth (via the BLE
// bridge) both carry it, so the badge line protocol above it is identical to
// USB.
//
// Built only from primitives the badge firmware has (AES-ECB, SHA-256):
//
//	badge -> host  "BADGER1 <id> <nb>\n"          nb: 16 random bytes, hex
//	host  -> badge "<nh> <proofH>\n"               proofH = HMAC(K, "host"|nb|nh)
//	badge -> host  "<proofB>\n"                    proofB = HMAC(K, "badge"|nb|nh)
//
// Each direction then gets its own keys, kE = HMAC(K, "enc"|dir|nb|nh) and
// kM = HMAC(K, "mac"|dir|nb|nh), and sends frames:
//
//	len u16 | ctr u64 | ciphertext | tag (16 bytes)
//
// ciphertext = plaintext XOR AES-256(kE, ctr|blockIndex) (CTR mode built from
// ECB), tag = HMAC(kM, ctr|ciphertext)[:16]. Counters start at 0 and must
// increase by exactly one, which rejects replayed, dropped or reordered frames.
package link

import (
	"bufio"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
)

const (
	Magic        = "BADGER1"
	KeySize      = 32
	nonceSize    = 16
	tagSize      = 16
	MaxPlaintext = 4096
	maxLine      = 256
)

var (
	ErrAuth       = errors.New("link: authentication failed")
	ErrUnknown    = errors.New("link: unknown badge")
	ErrProtocol   = errors.New("link: protocol error")
	ErrBadCounter = errors.New("link: frame out of order or replayed")
	idPattern     = regexp.MustCompile(`^[0-9a-f]{8}$`)
)

// ValidID reports whether s is a well-formed badge ID (8 lowercase hex chars).
func ValidID(s string) bool { return idPattern.MatchString(s) }

func mac(key []byte, parts ...[]byte) []byte {
	h := hmac.New(sha256.New, key)
	for _, p := range parts {
		h.Write(p)
	}
	return h.Sum(nil)
}

// readLine reads one handshake line without consuming bytes past '\n', so the
// framed stream that follows stays intact.
func readLine(r io.Reader) (string, error) {
	var b []byte
	one := make([]byte, 1)
	for len(b) < maxLine {
		if _, err := io.ReadFull(r, one); err != nil {
			return "", err
		}
		if one[0] == '\n' {
			return strings.TrimRight(string(b), "\r"), nil
		}
		b = append(b, one[0])
	}
	return "", ErrProtocol
}

func unhex(s string, n int) ([]byte, error) {
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != n {
		return nil, ErrProtocol
	}
	return b, nil
}

// Accept runs the host side of the handshake. lookup returns the pairing key
// for a badge ID.
func Accept(rw io.ReadWriter, lookup func(id string) ([]byte, bool)) (*Conn, string, error) {
	line, err := readLine(rw)
	if err != nil {
		return nil, "", err
	}
	f := strings.Fields(line)
	if len(f) != 3 || f[0] != Magic || !ValidID(f[1]) {
		return nil, "", ErrProtocol
	}
	id := f[1]
	nb, err := unhex(f[2], nonceSize)
	if err != nil {
		return nil, id, err
	}
	key, ok := lookup(id)
	if !ok || len(key) != KeySize {
		return nil, id, ErrUnknown
	}
	nh := make([]byte, nonceSize)
	if _, err := rand.Read(nh); err != nil {
		return nil, id, err
	}
	proofH := mac(key, []byte("host"), nb, nh)
	if _, err := fmt.Fprintf(rw, "%x %x\n", nh, proofH); err != nil {
		return nil, id, err
	}
	line, err = readLine(rw)
	if err != nil {
		return nil, id, err
	}
	proofB, err := unhex(strings.TrimSpace(line), sha256.Size)
	if err != nil {
		return nil, id, err
	}
	if !hmac.Equal(proofB, mac(key, []byte("badge"), nb, nh)) {
		return nil, id, ErrAuth
	}
	c, err := newConn(rw, key, nb, nh, "h2b", "b2h")
	return c, id, err
}

// Dial runs the badge side of the handshake (used by tests and the simulator).
func Dial(rw io.ReadWriter, id string, key []byte) (*Conn, error) {
	nb := make([]byte, nonceSize)
	if _, err := rand.Read(nb); err != nil {
		return nil, err
	}
	if _, err := fmt.Fprintf(rw, "%s %s %x\n", Magic, id, nb); err != nil {
		return nil, err
	}
	line, err := readLine(rw)
	if err != nil {
		return nil, err
	}
	f := strings.Fields(line)
	if len(f) != 2 {
		return nil, ErrProtocol
	}
	nh, err := unhex(f[0], nonceSize)
	if err != nil {
		return nil, err
	}
	proofH, err := unhex(f[1], sha256.Size)
	if err != nil {
		return nil, err
	}
	if !hmac.Equal(proofH, mac(key, []byte("host"), nb, nh)) {
		return nil, ErrAuth
	}
	if _, err := fmt.Fprintf(rw, "%x\n", mac(key, []byte("badge"), nb, nh)); err != nil {
		return nil, err
	}
	return newConn(rw, key, nb, nh, "b2h", "h2b")
}

type half struct {
	block cipher.Block
	mac   []byte
	ctr   uint64
}

func newHalf(key, nb, nh []byte, dir string) (half, error) {
	b, err := aes.NewCipher(mac(key, []byte("enc"+dir), nb, nh))
	if err != nil {
		return half{}, err
	}
	return half{block: b, mac: mac(key, []byte("mac"+dir), nb, nh)}, nil
}

func (h *half) xor(ctr uint64, p []byte) {
	var in, ks [16]byte
	binary.BigEndian.PutUint64(in[:8], ctr)
	for i := 0; i < len(p); i += 16 {
		binary.BigEndian.PutUint64(in[8:], uint64(i/16))
		h.block.Encrypt(ks[:], in[:])
		for j := 0; j < 16 && i+j < len(p); j++ {
			p[i+j] ^= ks[j]
		}
	}
}

// Conn is an established link. It is an io.ReadWriter of plaintext bytes.
type Conn struct {
	r    *bufio.Reader
	w    io.Writer
	wmu  sync.Mutex
	out  half
	in   half
	rbuf []byte
}

func newConn(rw io.ReadWriter, key, nb, nh []byte, out, in string) (*Conn, error) {
	o, err := newHalf(key, nb, nh, out)
	if err != nil {
		return nil, err
	}
	i, err := newHalf(key, nb, nh, in)
	if err != nil {
		return nil, err
	}
	return &Conn{r: bufio.NewReader(rw), w: rw, out: o, in: i}, nil
}

func (c *Conn) Write(p []byte) (int, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	n := 0
	for len(p) > 0 {
		chunk := p[:min(len(p), MaxPlaintext)]
		frame := make([]byte, 2+8+len(chunk)+tagSize)
		binary.BigEndian.PutUint16(frame, uint16(8+len(chunk)+tagSize))
		binary.BigEndian.PutUint64(frame[2:], c.out.ctr)
		ct := frame[10 : 10+len(chunk)]
		copy(ct, chunk)
		c.out.xor(c.out.ctr, ct)
		copy(frame[10+len(chunk):], mac(c.out.mac, frame[2:10+len(chunk)])[:tagSize])
		if _, err := c.w.Write(frame); err != nil {
			return n, err
		}
		c.out.ctr++
		n += len(chunk)
		p = p[len(chunk):]
	}
	return n, nil
}

func (c *Conn) Read(p []byte) (int, error) {
	for len(c.rbuf) == 0 {
		if err := c.readFrame(); err != nil {
			return 0, err
		}
	}
	n := copy(p, c.rbuf)
	c.rbuf = c.rbuf[n:]
	return n, nil
}

func (c *Conn) readFrame() error {
	var hdr [2]byte
	if _, err := io.ReadFull(c.r, hdr[:]); err != nil {
		return err
	}
	n := int(binary.BigEndian.Uint16(hdr[:]))
	if n < 8+tagSize || n > 8+MaxPlaintext+tagSize {
		return ErrProtocol
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(c.r, body); err != nil {
		return err
	}
	signed, tag := body[:n-tagSize], body[n-tagSize:]
	if !hmac.Equal(tag, mac(c.in.mac, signed)[:tagSize]) {
		return ErrAuth
	}
	ctr := binary.BigEndian.Uint64(signed[:8])
	if ctr != c.in.ctr {
		return ErrBadCounter
	}
	c.in.ctr++
	ct := signed[8:]
	c.in.xor(ctr, ct)
	c.rbuf = ct
	return nil
}
