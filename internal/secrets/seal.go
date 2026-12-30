// Package secrets packs a list of private files into one encrypted file, and
// unpacks it.
//
// The file is what these two commands read and write, so a machine with nothing
// installed can still open it:
//
//	tar czf - .ssh | openssl enc -aes-256-cbc -pbkdf2 -iter 600000 -salt -out secrets.enc
//	openssl enc -d -aes-256-cbc -pbkdf2 -iter 600000 -in secrets.enc | tar xzf - -C ~
//
// Nothing here prints or logs what is in a file, and nothing unencrypted is
// written anywhere but its final place.
package secrets

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"errors"
)

const (
	magic = "Salted__" // how openssl marks its files; 8 bytes of salt follow
	// Rounds makes each guess at the password slow, because this file is meant to
	// sit in somebody's cloud storage.
	Rounds = 600_000
	// openssl's own number, for a file made without -iter.
	oldRounds = 10_000
)

var (
	ErrPassword = errors.New("that password doesn't open this file, or the file is damaged")
	ErrNotOurs  = errors.New("this isn't an encrypted backup")
)

func keys(password string, salt []byte, rounds int) (cipher.Block, []byte, error) {
	k, err := pbkdf2.Key(sha256.New, password, salt, rounds, 48)
	if err != nil {
		return nil, nil, err
	}
	block, err := aes.NewCipher(k[:32])
	return block, k[32:], err
}

func seal(plain []byte, password string) ([]byte, error) {
	salt := make([]byte, 8)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	block, iv, err := keys(password, salt, Rounds)
	if err != nil {
		return nil, err
	}
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	body := append(bytes.Clone(plain), bytes.Repeat([]byte{byte(pad)}, pad)...)
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(body, body)
	return append(append([]byte(magic), salt...), body...), nil
}

// open says ErrPassword for a file cut short too: the two look the same.
func open(sealed []byte, password string) ([]byte, error) {
	if len(sealed) < 16 || string(sealed[:8]) != magic {
		return nil, ErrNotOurs
	}
	salt, body := sealed[8:16], sealed[16:]
	if len(body) == 0 || len(body)%aes.BlockSize != 0 {
		return nil, ErrPassword
	}
	for _, rounds := range []int{Rounds, oldRounds} {
		block, iv, err := keys(password, salt, rounds)
		if err != nil {
			return nil, err
		}
		plain := make([]byte, len(body))
		cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, body)
		pad := int(plain[len(plain)-1])
		if pad < 1 || pad > aes.BlockSize || !bytes.HasSuffix(plain, bytes.Repeat([]byte{byte(pad)}, pad)) {
			continue
		}
		// Padding alone comes out right by luck once in 256 tries.
		if plain = plain[:len(plain)-pad]; bytes.HasPrefix(plain, []byte{0x1f, 0x8b, 8}) {
			return plain, nil
		}
	}
	return nil, ErrPassword
}
