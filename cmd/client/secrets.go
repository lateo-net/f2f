package main

import (
	"fmt"

	"f2f/internal/files"
	"f2f/internal/index"
	"f2f/internal/session"
)

// communitySecrets returns the current secret, then the previous one when it
// is still stored. Writers use only the first value. Readers try both so a
// blob written before the last rotation still opens during the grace period.
func communitySecrets(comm CommunityConfig) []string {
	out := make([]string, 0, 2)
	if comm.Secret != "" {
		out = append(out, comm.Secret)
	}
	if comm.PreviousSecret != "" && comm.PreviousSecret != comm.Secret {
		out = append(out, comm.PreviousSecret)
	}
	return out
}

// decryptWallSecrets opens a wall or community-item blob with the current
// secret, then with the previous secret.
func decryptWallSecrets(comm CommunityConfig, blob []byte, dest any) error {
	var last error
	for _, secret := range communitySecrets(comm) {
		if err := index.DecryptWall(secret, blob, dest); err == nil {
			return nil
		} else {
			last = err
		}
	}
	if last == nil {
		return fmt.Errorf("community secret missing")
	}
	return last
}

// decryptWallAny opens a wall blob with the first secret that works.
func decryptWallAny(secrets []string, blob []byte, dest any) error {
	var last error
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		if err := index.DecryptWall(secret, blob, dest); err == nil {
			return nil
		} else {
			last = err
		}
	}
	if last == nil {
		return fmt.Errorf("community secret missing")
	}
	return last
}

// decryptIndexSecrets opens a file index with the current secret, then the previous one.
func decryptIndexSecrets(comm CommunityConfig, blob []byte) ([]files.FileMeta, error) {
	var last error
	for _, secret := range communitySecrets(comm) {
		metas, err := index.DecryptFileIndex(secret, blob)
		if err == nil {
			return metas, nil
		}
		last = err
	}
	if last == nil {
		return nil, fmt.Errorf("community secret missing")
	}
	return nil, last
}

// decryptRelaySecrets opens a relay payload with the current secret, then the previous one.
func decryptRelaySecrets(comm CommunityConfig, ciphertext []byte) ([]byte, error) {
	var last error
	for _, secret := range communitySecrets(comm) {
		plain, err := session.DecryptRelay(secret, comm.ID, ciphertext)
		if err == nil {
			return plain, nil
		}
		last = err
	}
	if last == nil {
		return nil, fmt.Errorf("community secret missing")
	}
	return nil, last
}

// rekeyPlain is the content of the opaque rekey blob. It is encrypted with
// the previous community secret and never sent in cleartext to the server.
type rekeyPlain struct {
	Secret     string `json:"secret"`
	Generation int    `json:"generation"`
}

// encryptRekeyBlob seals the next secret with the previous community secret.
func encryptRekeyBlob(previousSecret, nextSecret string, generation int) ([]byte, error) {
	return index.EncryptWall(previousSecret, rekeyPlain{Secret: nextSecret, Generation: generation})
}

// decryptRekeyBlob opens a rekey blob with the previous community secret.
func decryptRekeyBlob(previousSecret string, blob []byte) (rekeyPlain, error) {
	var plain rekeyPlain
	if err := index.DecryptWall(previousSecret, blob, &plain); err != nil {
		return rekeyPlain{}, err
	}
	if plain.Secret == "" || plain.Generation < 1 {
		return rekeyPlain{}, fmt.Errorf("invalid rekey blob")
	}
	return plain, nil
}
