package app

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/gotd/td/tg"
)

type jumpPage struct {
	Messages []archivedView `json:"messages"`
	HasOlder bool           `json:"hasOlder"`
	HasNewer bool           `json:"hasNewer"`
	Jump     *struct {
		Anchor int  `json:"anchor"`
		Found  bool `json:"found"`
	} `json:"jump"`
}

func TestMessageArchiveJumps(t *testing.T) {
	a, token := archiveTestApp(t, true)
	var msgs []tg.MessageClass
	for i := 1; i <= 100; i++ {
		msgs = append(msgs, archiveMsg(i, 1000+i*10, "m"))
	}
	a.archiveMessages(context.Background(), "acct1", msgs, newArchiveNames(nil, nil))
	get := func(q string) jumpPage {
		t.Helper()
		code, body := archiveGet(t, a, token, "/api/chats/"+archiveGroup+"/messages?limit=10&"+q)
		var p jumpPage
		if code != 200 || json.Unmarshal([]byte(body), &p) != nil {
			t.Fatalf("%s: %d %s", q, code, body)
		}
		return p
	}
	ids := func(p jumpPage) (first, last int) { return p.Messages[0].ID, p.Messages[len(p.Messages)-1].ID }

	p := get("around=50")
	if f, l := ids(p); len(p.Messages) != 10 || f != 45 || l != 54 || !p.HasOlder || !p.HasNewer || p.Jump.Anchor != 50 || !p.Jump.Found {
		t.Fatalf("around=50 %d..%d %+v", f, l, p)
	}
	p = get("oldest=1")
	if f, l := ids(p); f != 1 || l != 10 || p.HasOlder || !p.HasNewer || p.Jump.Anchor != 1 {
		t.Fatalf("oldest %d..%d %+v", f, l, p)
	}
	// 1000+35*10=1350: date 1345 lands on message 35.
	p = get("date=1345")
	if f, _ := ids(p); f != 30 || p.Jump.Anchor != 35 {
		t.Fatalf("date %d %+v", f, p.Jump)
	}
	p = get("date=99999999")
	if _, l := ids(p); l != 100 || p.HasNewer || p.Jump.Anchor != 100 {
		t.Fatalf("future date %d %+v", l, p)
	}
	p = get("date=1")
	if f, _ := ids(p); f != 1 || p.HasOlder {
		t.Fatalf("early date %d %+v", f, p)
	}
	p = get("around=4242")
	if len(p.Messages) != 0 || p.Jump.Found {
		t.Fatalf("missing message %+v", p)
	}
	p = get("around=2")
	if f, l := ids(p); f != 1 || l != 10 || p.HasOlder || !p.HasNewer {
		t.Fatalf("near start %d..%d %+v", f, l, p)
	}
	if p = get(""); p.Jump != nil || p.Messages[len(p.Messages)-1].ID != 100 {
		t.Fatalf("plain page %+v", p.Jump)
	}
	if code, _ := archiveGet(t, a, token, "/api/chats/"+archiveGroup+"/messages?date=abc"); code != 400 {
		t.Fatalf("bad date %d", code)
	}
}
