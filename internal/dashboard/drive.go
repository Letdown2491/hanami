package dashboard

import (
	"context"
	"errors"

	"hanami/internal/appdata"
	"hanami/internal/drive"
	"hanami/internal/session"
)

// loadDriveKey returns the session user's drive key, unlocking it once and caching
// it for the session (keyed by pubkey, guarded by d.mu). It returns ok=false when
// no drive key exists yet, or when the session can't decrypt (no signer). One
// signer decrypt per session; later calls hit the cache and never touch the signer.
func (d *Dashboard) loadDriveKey(ctx context.Context, sess *session.Session) ([drive.KeyLen]byte, bool) {
	var zero [drive.KeyLen]byte
	if sess == nil {
		return zero, false
	}
	d.mu.Lock()
	if k, ok := d.driveKeys[sess.Pubkey]; ok {
		d.mu.Unlock()
		return k, true
	}
	d.mu.Unlock()

	_, dec := d.appdataCrypto(ctx, sess)
	if dec == nil {
		return zero, false // read-only session: can't unlock
	}
	evs := d.fetchAppData(ctx, sess.Relays, sess.Pubkey, appdata.NSDriveKey)
	ev, ok := evs[appdata.NSDriveKey]
	if !ok {
		return zero, false // no drive yet
	}
	var doc drive.KeyDoc
	if err := appdata.Parse(ev, dec, &doc); err != nil {
		return zero, false
	}
	k, err := doc.Decode()
	if err != nil {
		return zero, false
	}
	d.mu.Lock()
	d.driveKeys[sess.Pubkey] = k
	d.mu.Unlock()
	return k, true
}

// ensureDriveKey returns the session user's drive key, creating and publishing one
// on first use. It requires a signer (to encrypt + publish); a read-only session or
// a publish failure returns an error.
func (d *Dashboard) ensureDriveKey(ctx context.Context, sess *session.Session) ([drive.KeyLen]byte, error) {
	if k, ok := d.loadDriveKey(ctx, sess); ok {
		return k, nil
	}
	var zero [drive.KeyLen]byte
	enc, _ := d.appdataCrypto(ctx, sess)
	if enc == nil {
		return zero, errors.New("sign in with a signer to create your drive")
	}
	k, err := drive.NewKey()
	if err != nil {
		return zero, err
	}
	ev, err := appdata.Event(appdata.NSDriveKey, enc, drive.Wrap(k))
	if err != nil {
		return zero, err
	}
	if err := d.publish(ctx, sess, ev); err != nil {
		return zero, err
	}
	d.mu.Lock()
	d.driveKeys[sess.Pubkey] = k
	d.mu.Unlock()
	return k, nil
}

// forgetDriveKey drops a cached drive key (on logout), so the unlocked key does not
// linger in memory after the session ends.
func (d *Dashboard) forgetDriveKey(pubkey string) {
	d.mu.Lock()
	delete(d.driveKeys, pubkey)
	d.mu.Unlock()
}
