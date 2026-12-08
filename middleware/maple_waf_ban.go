/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
package middleware

import (
	"hash/maphash"
	"net/netip"
	"sync"
	"sync/atomic"
)

const (
	mapleBanShardCount = 32
	// mapleBanMaxEntries bounds the memory of the strike table. When a shard
	// is full and holds nothing expired, new addresses are not tracked (the
	// firewall fails open instead of evicting a live ban).
	mapleBanMaxEntries = 65536
)

type mapleStrikeEntry struct {
	windowStart int64
	strikes     int
	bannedUntil int64
}

type mapleBanShard struct {
	mutex   sync.Mutex
	entries map[string]*mapleStrikeEntry
}

// mapleBanTable is an in-memory, per-node strike counter and temporary ban
// list keyed by client address (IPv4 address or IPv6 /64). Lookups are O(1);
// while no ban is active the request path takes no lock at all.
type mapleBanTable struct {
	seed           maphash.Seed
	shards         [mapleBanShardCount]mapleBanShard
	latestBanUntil atomic.Int64
}

func newMapleBanTable() *mapleBanTable {
	table := &mapleBanTable{seed: maphash.MakeSeed()}
	for i := range table.shards {
		table.shards[i].entries = make(map[string]*mapleStrikeEntry)
	}
	return table
}

func (t *mapleBanTable) shard(key string) *mapleBanShard {
	return &t.shards[maphash.String(t.seed, key)%mapleBanShardCount]
}

// anyActive reports whether some ban may still be running; it is lock-free.
func (t *mapleBanTable) anyActive(now int64) bool {
	return t.latestBanUntil.Load() > now
}

// bannedFor returns the remaining ban in seconds, or 0.
func (t *mapleBanTable) bannedFor(key string, now int64) int64 {
	if t.latestBanUntil.Load() <= now {
		return 0
	}
	shard := t.shard(key)
	shard.mutex.Lock()
	defer shard.mutex.Unlock()
	entry, ok := shard.entries[key]
	if !ok || entry.bannedUntil <= now {
		return 0
	}
	return entry.bannedUntil - now
}

// strike counts one blocked request and reports whether it started a ban.
func (t *mapleBanTable) strike(key string, now int64, policy *mapleWafPolicy) bool {
	shard := t.shard(key)
	shard.mutex.Lock()
	defer shard.mutex.Unlock()
	entry, ok := shard.entries[key]
	if !ok {
		if len(shard.entries) >= mapleBanMaxEntries/mapleBanShardCount {
			for k, e := range shard.entries {
				if e.bannedUntil <= now && now-e.windowStart >= policy.banWindow {
					delete(shard.entries, k)
				}
			}
			if len(shard.entries) >= mapleBanMaxEntries/mapleBanShardCount {
				return false
			}
		}
		entry = &mapleStrikeEntry{windowStart: now}
		shard.entries[key] = entry
	}
	if entry.bannedUntil > now {
		return false
	}
	if now-entry.windowStart >= policy.banWindow {
		entry.windowStart, entry.strikes = now, 0
	}
	entry.strikes++
	if entry.strikes < policy.banThreshold {
		return false
	}
	entry.bannedUntil = now + policy.banDuration
	entry.windowStart, entry.strikes = now, 0
	for {
		latest := t.latestBanUntil.Load()
		if entry.bannedUntil <= latest || t.latestBanUntil.CompareAndSwap(latest, entry.bannedUntil) {
			return true
		}
	}
}

// clear drops every strike and ban, for example after an allowlist change.
func (t *mapleBanTable) clear() {
	for i := range t.shards {
		shard := &t.shards[i]
		shard.mutex.Lock()
		clear(shard.entries)
		shard.mutex.Unlock()
	}
	t.latestBanUntil.Store(0)
}

// mapleBanKey returns the ban key of a client address, or "" for addresses
// that must never be banned: loopback, private, link-local and unspecified
// addresses are the container's own probes, the tunnel or a reverse proxy
// whose real client address is unknown, and banning them would ban everyone.
func mapleBanKey(addr netip.Addr) string {
	if !addr.IsValid() {
		return ""
	}
	addr = addr.Unmap()
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsUnspecified() ||
		addr.IsLinkLocalMulticast() || addr.IsMulticast() {
		return ""
	}
	if addr.Is4() {
		return addr.String()
	}
	// One IPv6 subscriber usually owns a whole /64.
	prefix, err := addr.Prefix(64)
	if err != nil {
		return ""
	}
	return prefix.String()
}
