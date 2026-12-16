package service

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"dwz-admin/internal/model"
)

// F1: claiming a guest link must require the one-time claim token issued at
// creation. The public uid alone is not proof of ownership, so any logged-in
// member who merely knows a short code could otherwise hijack the link.

func claimHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func guestLink(uid, token string) *model.ShortUrl {
	return &model.ShortUrl{
		ID:             21,
		UID:            uid,
		LongURL:        "https://example.com/guest",
		URLHash:        urlHash("https://example.com/guest", "web"),
		Status:         1,
		Source:         "web",
		ClaimTokenHash: claimHash(token),
	}
}

func TestClaimLinks_RequiresMatchingToken(t *testing.T) {
	link := guestLink("abc123", "the-real-token")
	svc, _, sr := newMemberFixture(t, link, nil)

	// wrong token → failed, ownership untouched
	res, err := svc.ClaimLinks(7, []MemberClaimItem{{UID: "abc123", ClaimToken: "wrong"}})
	if err != nil {
		t.Fatalf("ClaimLinks: %v", err)
	}
	if len(res.Claimed) != 0 || len(res.Failed) != 1 || res.Failed[0] != "abc123" {
		t.Fatalf("wrong token must fail, got %+v", res)
	}
	if sr.lastUpdates != nil {
		t.Fatalf("wrong token must not write ownership, got %#v", sr.lastUpdates)
	}

	// empty token is dropped before any lookup
	if res, _ := svc.ClaimLinks(7, []MemberClaimItem{{UID: "abc123"}}); len(res.Claimed) != 0 || len(res.Failed) != 0 {
		t.Fatalf("missing token must not claim, got %+v", res)
	}

	// matching token → claimed and the token is cleared so it cannot be replayed
	res, err = svc.ClaimLinks(7, []MemberClaimItem{{UID: "abc123", ClaimToken: "the-real-token"}})
	if err != nil {
		t.Fatalf("ClaimLinks: %v", err)
	}
	if len(res.Claimed) != 1 || res.Claimed[0] != "abc123" {
		t.Fatalf("matching token must claim, got %+v", res)
	}
	if got, _ := sr.lastUpdates["member_id"].(uint64); got != 7 {
		t.Fatalf("member_id not set, got %#v", sr.lastUpdates["member_id"])
	}
	if got, ok := sr.lastUpdates["claim_token_hash"].(string); !ok || got != "" {
		t.Fatalf("claim token hash must be cleared, got %#v", sr.lastUpdates["claim_token_hash"])
	}
}

func TestClaimLinks_RejectsNonGuestAndTokenlessLinks(t *testing.T) {
	adminID := uint64(1)
	apiKeyID := uint64(3)
	cases := map[string]*model.ShortUrl{
		// admin-created link, even carrying a token hash
		"admin": {
			ID: 31, UID: "adm111", URLHash: "h-adm", Status: 1, Source: "admin",
			CreatedBy: &adminID, ClaimTokenHash: claimHash("tok"),
		},
		// public API link
		"apikey": {
			ID: 32, UID: "apk222", URLHash: "h-apk", Status: 1, Source: "api",
			APIKeyID: &apiKeyID, ClaimTokenHash: claimHash("tok"),
		},
		// legacy guest row without a claim token (pre-migration)
		"legacy": {
			ID: 33, UID: "leg333", URLHash: "h-leg", Status: 1, Source: "web",
		},
	}
	for name, link := range cases {
		svc, _, sr := newMemberFixture(t, link, nil)
		res, err := svc.ClaimLinks(7, []MemberClaimItem{{UID: link.UID, ClaimToken: "tok"}})
		if err != nil {
			t.Fatalf("%s: ClaimLinks: %v", name, err)
		}
		if len(res.Claimed) != 0 || len(res.Failed) != 1 {
			t.Fatalf("%s: must not be claimable, got %+v", name, res)
		}
		if sr.lastUpdates != nil {
			t.Fatalf("%s: must not write ownership, got %#v", name, sr.lastUpdates)
		}
	}
}

func TestClaimLinks_SkipsOwnLinkAndFailsOthers(t *testing.T) {
	other := uint64(9)
	own := guestLink("abc123", "tok")
	own.MemberID = &other
	svc, _, _ := newMemberFixture(t, own, nil)

	res, err := svc.ClaimLinks(7, []MemberClaimItem{{UID: "abc123", ClaimToken: "tok"}})
	if err != nil {
		t.Fatalf("ClaimLinks: %v", err)
	}
	if len(res.Claimed) != 0 || len(res.Failed) != 1 {
		t.Fatalf("link owned by another member must fail, got %+v", res)
	}

	// same payload as the owner → skipped, not re-claimed
	res, _ = svc.ClaimLinks(other, []MemberClaimItem{{UID: "abc123", ClaimToken: "tok"}})
	if len(res.Claimed) != 0 || len(res.Skipped) != 1 {
		t.Fatalf("already-owned link must be skipped, got %+v", res)
	}
}
