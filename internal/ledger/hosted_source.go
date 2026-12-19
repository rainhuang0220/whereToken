package ledger

import (
	"crypto/rand"
	"encoding/hex"
)

const HostedSourceNonceKey = "hosted_source_nonce_v1"

// EnsureHostedSourceNonce also handles separate config directories pointing
// at one shared ledger. Only the winning insert defines the durable identity.
func (l *Ledger) EnsureHostedSourceNonce() (string, error) {
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := l.db.Exec("INSERT INTO meta(key,value) VALUES(?,?) ON CONFLICT(key) DO NOTHING", HostedSourceNonceKey, hex.EncodeToString(nonce[:])); err != nil {
		return "", err
	}
	var id string
	err := l.db.QueryRow("SELECT value FROM meta WHERE key=?", HostedSourceNonceKey).Scan(&id)
	return id, err
}
