package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-a-14"
)

var revokeBase = time.Date(2026, 4, 6, 0, 0, 0, 0, time.UTC)

func newCompactor() *impl.RevocationShardCompactor {
	return impl.NewRevocationShardCompactor(impl.CompactorConfig{
		ShardCapacity: 8,
		Bucket:        72 * time.Hour,
	})
}

func entry(token string, issued time.Time) impl.RevocationEntry {
	return impl.RevocationEntry{
		TokenID:   token,
		Issuer:    "issuer-a",
		IssuedAt:  issued,
		RevokedAt: issued.Add(time.Hour),
		Reason:    "key compromise",
	}
}

func mustAdd(t *testing.T, c *impl.RevocationShardCompactor, e impl.RevocationEntry) impl.ShardRef {
	t.Helper()
	ref, err := c.Add(e)
	if err != nil {
		t.Fatalf("add %q: %v", e.TokenID, err)
	}
	if ref.ShardID == "" {
		t.Fatalf("add %q returned an empty shard id", e.TokenID)
	}
	return ref
}

func TestAddRejectsIncompleteEntry(t *testing.T) {
	c := newCompactor()
	cases := []impl.RevocationEntry{
		{TokenID: "", Issuer: "issuer-a", IssuedAt: revokeBase, RevokedAt: revokeBase},
		{TokenID: "tok-1", Issuer: "issuer-a", RevokedAt: revokeBase},
		{TokenID: "tok-1", Issuer: "issuer-a", IssuedAt: revokeBase},
	}
	for _, e := range cases {
		if _, err := c.Add(e); !errors.Is(err, impl.ErrBadEntry) {
			t.Fatalf("entry %+v: want ErrBadEntry, got %v", e, err)
		}
	}
}

func TestAddRoutesToBucketShard(t *testing.T) {
	c := newCompactor()
	ref := mustAdd(t, c, entry("tok-1", revokeBase.Add(2*time.Hour)))
	if ref.Count != 1 || ref.Generation != 1 {
		t.Fatalf("unexpected ref %+v", ref)
	}
	bucket, err := time.Parse(time.RFC3339, ref.Bucket)
	if err != nil {
		t.Fatalf("bucket %q is not RFC3339: %v", ref.Bucket, err)
	}
	if want := revokeBase.Truncate(72 * time.Hour); !bucket.Equal(want) {
		t.Fatalf("want bucket %v, got %v", want, bucket)
	}
}

func TestAddSameTokenIsIdempotent(t *testing.T) {
	c := newCompactor()
	e := entry("tok-1", revokeBase.Add(time.Hour))
	first := mustAdd(t, c, e)
	second := mustAdd(t, c, e)
	if second.ShardID != first.ShardID {
		t.Fatalf("want the same shard, got %q and %q", first.ShardID, second.ShardID)
	}
	if second.Count != 1 {
		t.Fatalf("duplicate must not be counted twice, got %d", second.Count)
	}
	if got := c.Total(); got != 1 {
		t.Fatalf("want one revoked token, got %d", got)
	}
}

func TestAddRejectsFullShard(t *testing.T) {
	c := impl.NewRevocationShardCompactor(impl.CompactorConfig{ShardCapacity: 2, Bucket: 72 * time.Hour})
	mustAdd(t, c, entry("tok-1", revokeBase.Add(time.Hour)))
	mustAdd(t, c, entry("tok-2", revokeBase.Add(2*time.Hour)))
	if _, err := c.Add(entry("tok-3", revokeBase.Add(3*time.Hour))); !errors.Is(err, impl.ErrShardFull) {
		t.Fatalf("want ErrShardFull, got %v", err)
	}
	if got := c.Total(); got != 2 {
		t.Fatalf("want two kept entries, got %d", got)
	}
}

func TestContainsFindsRevokedToken(t *testing.T) {
	c := newCompactor()
	mustAdd(t, c, entry("tok-1", revokeBase.Add(time.Hour)))
	hit, err := c.Contains("tok-1", revokeBase.Add(90*time.Minute))
	if err != nil {
		t.Fatalf("contains: %v", err)
	}
	if !hit {
		t.Fatalf("want the revoked token to be found")
	}
	miss, err := c.Contains("tok-9", revokeBase.Add(90*time.Minute))
	if err != nil {
		t.Fatalf("contains unknown: %v", err)
	}
	if miss {
		t.Fatalf("unknown token must not be reported as revoked")
	}
}

func TestContainsRejectsEmptyToken(t *testing.T) {
	c := newCompactor()
	if _, err := c.Contains("", revokeBase); !errors.Is(err, impl.ErrBadEntry) {
		t.Fatalf("want ErrBadEntry, got %v", err)
	}
}

func TestCompactCollapsesOlderEntries(t *testing.T) {
	c := newCompactor()
	early := []string{"tok-early-1", "tok-early-2", "tok-early-3"}
	late := []string{"tok-late-1", "tok-late-2"}
	var ref impl.ShardRef
	for i, token := range early {
		ref = mustAdd(t, c, entry(token, revokeBase.Add(time.Duration(i+1)*time.Hour)))
	}
	for i, token := range late {
		ref = mustAdd(t, c, entry(token, revokeBase.Add(time.Duration(13+i)*time.Hour)))
	}
	stat, err := c.Compact(ref.ShardID, revokeBase.Add(12*time.Hour))
	if err != nil {
		t.Fatalf("compact: %v", err)
	}
	if stat.Entries != 2 || stat.Ranges != 1 || stat.Dropped != 0 {
		t.Fatalf("unexpected stat %+v", stat)
	}
	for _, token := range append(early, late...) {
		hit, err := c.Contains(token, revokeBase.Add(15*time.Hour))
		if err != nil {
			t.Fatalf("contains %q: %v", token, err)
		}
		if !hit {
			t.Fatalf("token %q must stay revoked after compaction", token)
		}
	}
}

func TestCompactRejectsUnknownShard(t *testing.T) {
	c := newCompactor()
	if _, err := c.Compact("shard-missing", revokeBase); !errors.Is(err, impl.ErrUnknownShard) {
		t.Fatalf("want ErrUnknownShard, got %v", err)
	}
}

func TestCompactRejectsZeroCutoff(t *testing.T) {
	c := newCompactor()
	ref := mustAdd(t, c, entry("tok-1", revokeBase.Add(time.Hour)))
	if _, err := c.Compact(ref.ShardID, time.Time{}); !errors.Is(err, impl.ErrBadCutoff) {
		t.Fatalf("want ErrBadCutoff, got %v", err)
	}
}

func TestPublishStampsManifest(t *testing.T) {
	c := newCompactor()
	first := mustAdd(t, c, entry("tok-1", revokeBase.Add(time.Hour)))
	mustAdd(t, c, entry("tok-2", revokeBase.Add(2*time.Hour)))
	second := mustAdd(t, c, entry("tok-3", revokeBase.Add(80*time.Hour)))
	manifest, err := c.Publish([]string{first.ShardID, second.ShardID})
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if manifest.Version != 1 || manifest.Total != 3 || len(manifest.Shards) != 2 {
		t.Fatalf("unexpected manifest %+v", manifest)
	}
	next, err := c.Publish([]string{first.ShardID, second.ShardID})
	if err != nil {
		t.Fatalf("second publish: %v", err)
	}
	if next.Version != 2 {
		t.Fatalf("want manifest version 2, got %d", next.Version)
	}
}

func TestPublishRejectsBadShardList(t *testing.T) {
	c := newCompactor()
	if _, err := c.Publish([]string{"shard-missing"}); !errors.Is(err, impl.ErrUnknownShard) {
		t.Fatalf("want ErrUnknownShard, got %v", err)
	}
	if _, err := c.Publish(nil); !errors.Is(err, impl.ErrBadShardList) {
		t.Fatalf("want ErrBadShardList, got %v", err)
	}
}

func TestMergeCombinesShards(t *testing.T) {
	c := newCompactor()
	first := mustAdd(t, c, entry("tok-1", revokeBase.Add(time.Hour)))
	mustAdd(t, c, entry("tok-2", revokeBase.Add(2*time.Hour)))
	second := mustAdd(t, c, entry("tok-3", revokeBase.Add(80*time.Hour)))
	mustAdd(t, c, entry("tok-4", revokeBase.Add(81*time.Hour)))
	merged, err := c.Merge([]string{first.ShardID, second.ShardID})
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if merged.Count != 4 {
		t.Fatalf("want four merged entries, got %+v", merged)
	}
	generation, err := c.Generation(merged.ShardID)
	if err != nil || generation != 2 {
		t.Fatalf("want merged generation 2, got %d err %v", generation, err)
	}
	for _, token := range []string{"tok-1", "tok-2", "tok-3", "tok-4"} {
		hit, err := c.Contains(token, revokeBase.Add(90*time.Hour))
		if err != nil {
			t.Fatalf("contains %q: %v", token, err)
		}
		if !hit {
			t.Fatalf("token %q must stay revoked after merge", token)
		}
	}
	if got := c.Total(); got != 4 {
		t.Fatalf("want four distinct tokens after merge, got %d", got)
	}
}

func TestMergeRejectsSingleShard(t *testing.T) {
	c := newCompactor()
	ref := mustAdd(t, c, entry("tok-1", revokeBase.Add(time.Hour)))
	if _, err := c.Merge([]string{ref.ShardID}); !errors.Is(err, impl.ErrBadShardList) {
		t.Fatalf("want ErrBadShardList, got %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	c := newCompactor()
	ref := mustAdd(t, c, entry("tok-1", revokeBase.Add(time.Hour)))
	mustAdd(t, c, entry("tok-2", revokeBase.Add(2*time.Hour)))
	if _, err := c.Compact(ref.ShardID, revokeBase.Add(90*time.Minute)); err != nil {
		t.Fatalf("compact: %v", err)
	}
	if _, err := c.Publish([]string{ref.ShardID}); err != nil {
		t.Fatalf("publish: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := newCompactor()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := restored.Total(); got != 2 {
		t.Fatalf("want two tokens after restore, got %d", got)
	}
	hit, err := restored.Contains("tok-1", revokeBase.Add(2*time.Hour))
	if err != nil {
		t.Fatalf("contains after restore: %v", err)
	}
	if !hit {
		t.Fatalf("compacted token must stay revoked after restore")
	}
	manifest, ok := restored.Published(1)
	if !ok || manifest.Total != 2 {
		t.Fatalf("want published manifest with two tokens, got %+v ok=%v", manifest, ok)
	}
}

func TestRestoreRejectsCorruptPayload(t *testing.T) {
	c := newCompactor()
	mustAdd(t, c, entry("tok-1", revokeBase.Add(time.Hour)))
	if err := c.Restore([]byte("not a snapshot at all")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("want ErrBadSnapshot, got %v", err)
	}
	if got := c.Total(); got != 1 {
		t.Fatalf("state must survive a rejected restore, got %d", got)
	}
}
