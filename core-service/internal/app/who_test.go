package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNamesInASearch(t *testing.T) {
	all := []namedPerson{{1, "Anna", foldName("Anna")}, {2, "Anna Maria", foldName("Anna Maria")}, {3, "Ольга", foldName("Ольга")}, {4, "น้องฟ้า", foldName("น้องฟ้า")}, {5, "anna", foldName("anna")}}
	for _, one := range []struct{ search, who, rest string }{
		{"Anna", "[[1 5]]", ""},
		{"ANNA on a Bike", "[[1 5]]", "on a Bike"},
		{"anna maria beach", "[[2]]", "beach"},
		{"beach ольга Anna", "[[3] [1 5]]", "beach"},
		{"น้องฟ้า ทะเล", "[[4]]", "ทะเล"},
		{"Annabel", "[]", "Annabel"},
		{"", "[]", ""},
	} {
		who, rest := peopleIn(all, one.search)
		slices.SortFunc(who, func(a, b []int64) int { return int(b[0]%3 - a[0]%3) })
		if got := fmt.Sprint(who); rest != one.rest || len(got) != len(one.who) {
			t.Errorf("%q: %v, %q", one.search, who, rest)
		}
	}
	for term, want := range map[string]string{"ann": "[1 2 5]", "mar": "[2]", "nna": "[]", "anna m": "[2]", "maria anna": "[]", "ольг": "[3]", " ": "[]"} {
		if got := fmt.Sprint(append([]int64{}, peopleLike(all, term)...)); got != want {
			t.Errorf("%q: %s", term, got)
		}
	}
}

// Files are found, collected and forgotten by who is in them and by what they
// show, whatever happens to the groups of faces meanwhile.
func TestPeopleAndPicturesAtWork(t *testing.T) {
	real := newPictureViewer
	newPictureViewer = func(string) pictureViewer { return &viewerFake{} }
	defer func() { newPictureViewer = real }()
	a, token := hookTestApp(t)
	ctx := context.Background()
	call := func(method, path, body string, want int) map[string]any {
		t.Helper()
		return watchCall(t, a, token, method, path, body, want)
	}
	found := func(path string) string {
		t.Helper()
		var ids []string
		for _, f := range call("GET", path, "", 200)["files"].([]any) {
			ids = append(ids, fmt.Sprint(f.(map[string]any)["id"]))
		}
		slices.Sort(ids)
		return strings.Join(ids, " ")
	}
	for id, wide := range []int{20, 20, 30, 40} {
		pictureFile(t, a, id+1, wide, "photo")
	}
	trashExec(t, a, `UPDATE downloads SET file_name='f'||id||'.jpg',status='completed'`)
	person := func(id int, name string, files ...int) {
		t.Helper()
		trashExec(t, a, `INSERT INTO people(id,label,embedding_centroid,face_count,created_at,updated_at) VALUES(?,NULLIF(?,''),x'00',1,1,1)`, id, name)
		for _, f := range files {
			trashExec(t, a, `INSERT INTO faces(download_id,x,y,w,h,embedding,person_id) VALUES(?,1,1,9,9,x'00',?)`, f, id)
		}
	}
	person(1, "Anna", 1, 3)
	person(2, "Ben Ho", 3)
	person(3, "", 2)

	// Search by name, without search by picture.
	for search, want := range map[string]string{"anna": "1 3", "ann": "1 3", "ho": "3", "Anna+ben": "3", "anna+zebra": "", "nna": ""} {
		if got := found("/api/downloads/search?q=" + search); got != want {
			t.Errorf("%s: %q", search, got)
		}
	}
	if got := found("/api/downloads/all?person=ANNA"); got != "1 3" {
		t.Error(got)
	}
	if got := found("/api/downloads/all?person=Nobody"); got != "" {
		t.Error(got)
	}
	people := call("GET", "/api/albums", "", 200)["people"].([]any)
	if len(people) != 2 || people[0].(map[string]any)["name"] != "Anna" || people[0].(map[string]any)["count"] != 2.0 {
		t.Error(people)
	}

	// The guest is told no names, only what an album finds.
	saved := call("POST", "/api/albums", `{"name":"Of Anna","search":{"q":"Anna"}}`, 200)["id"]
	guest, err := a.sessions.Create(ctx, "guest")
	if err != nil {
		t.Fatal(err)
	}
	if out := watchCall(t, a, guest, "GET", "/api/downloads/search?q=anna", "", 200); out["total"] != 0.0 {
		t.Error(out)
	}
	watchCall(t, a, guest, "GET", "/api/downloads/all?person=anna", "", 404)
	if out := watchCall(t, a, guest, "GET", "/api/albums", "", 200); out["people"] != nil {
		t.Error(out)
	}
	if out := watchCall(t, a, guest, "GET", fmt.Sprintf("/api/downloads/all?album=%v", saved), "", 200); out["total"] != 2.0 {
		t.Error(out)
	}

	rule := func(name, when, more string) string {
		return `{"name":"` + name + `","enabled":true,"existing":true,"when":{` + when + `},"do":{"pin":true}` + more + `}`
	}
	call("POST", "/api/automations", rule("x", `"shows":"a","alike":"much"`, ``), 400)
	id := call("POST", "/api/automations", rule("Pictures", `"shows":"thing 20"`, ``), 200)["id"]
	a.automations.work(ctx)
	list := call("GET", "/api/automations", "", 200)
	if first := list["automations"].([]any)[0].(map[string]any); first["problem"] != "pictures" || first["handled"] != 0.0 || list["pictures"] != false || len(list["people"].([]any)) != 2 {
		t.Fatal(list)
	}
	call("PUT", "/api/picture-search", `{"pack":"standard","auto":true}`, 200)
	call("POST", "/api/picture-search/existing", `{"run":true}`, 200)
	for start := time.Now(); trashText(t, a, `SELECT COUNT(*) FROM tgdl_sights WHERE status='done'`) != "4"; time.Sleep(10 * time.Millisecond) {
		if time.Since(start) > 10*time.Second {
			t.Fatal(trashText(t, a, `SELECT download_id||status||error FROM tgdl_sights`))
		}
	}
	// Anna with something: of the pictures that show it only hers.
	if got := found("/api/downloads/search?q=anna+thing+20"); got != "1" {
		t.Error(got)
	}
	if got := found("/api/downloads/search?q=thing+20"); got != "1 2" {
		t.Error(got)
	}
	pinned := func() string {
		t.Helper()
		return strings.ReplaceAll(trashText(t, a, `SELECT id FROM downloads WHERE pinned=1 ORDER BY id`), "\n", " ")
	}
	a.automations.work(ctx)
	if got := pinned(); got != "1 2" {
		t.Fatal(got)
	}
	// One that is looked at again counts as it is now.
	trashExec(t, a, `UPDATE tgdl_sights SET moments=(SELECT moments FROM tgdl_sights WHERE download_id=1),updated_at=updated_at+1 WHERE download_id=4`)
	a.automations.work(ctx)
	if got := pinned(); got != "1 2 4" {
		t.Fatal(got)
	}
	call("DELETE", fmt.Sprintf("/api/automations/%v", id), "", 200)
	a.automations.work(ctx)
	if n := len(a.automations.sights.saved); n != 0 {
		t.Error(n, "descriptions kept")
	}
	trashExec(t, a, `UPDATE downloads SET pinned=0`)

	seen := call("POST", "/api/automations/preview", rule("Anna", `"people":["anna"," anna "],"shows":"thing 30"`, ``), 200)
	if seen["total"] != 1.0 || seen["now"] != 1.0 {
		t.Fatal(seen)
	}
	call("POST", "/api/automations", rule("Anna", `"people":["anna"]`, ``), 200)
	call("POST", "/api/automations", rule("Both", `"people":["Anna","Ben Ho"],"words":["zebra"]`, ``), 200)
	a.automations.work(ctx)
	if got := pinned(); got != "1 3" {
		t.Fatal(got)
	}
	// Faces are grouped anew: other numbers, the same names.
	trashExec(t, a, `INSERT INTO people(id,label,embedding_centroid,face_count,created_at,updated_at) VALUES(11,'Anna',x'00',1,1,1)`)
	trashExec(t, a, `UPDATE faces SET person_id=11 WHERE person_id=1 OR download_id=2`)
	trashExec(t, a, `DELETE FROM people WHERE id IN (1,3)`)
	a.automations.work(ctx)
	if got := pinned(); got != "1 2 3" {
		t.Fatal(got)
	}
	// A new name goes along, no name at all is a problem.
	call("PATCH", "/api/ai/people/11", `{"label":"Anna Maria"}`, 200)
	if got := trashText(t, a, `SELECT json_extract(spec,'$.when.people') FROM tgdl_automations ORDER BY id`); got != "[\"Anna Maria\"]\n[\"Anna Maria\",\"Ben Ho\"]" {
		t.Fatal(got)
	}
	if got := trashText(t, a, `SELECT DISTINCT json_extract(spec,'$.when.types') FROM tgdl_automations`); got != `["3.71"]` {
		t.Fatal("older versions would take every file:", got)
	}
	if first := call("GET", "/api/automations", "", 200)["automations"].([]any)[0].(map[string]any); fmt.Sprint(first["when"].(map[string]any)["types"]) != "[]" {
		t.Fatal(first)
	}
	// A saved search is about her alone, also under a new name.
	trashExec(t, a, `INSERT INTO people(id,label,embedding_centroid,face_count,created_at,updated_at) VALUES(12,'Anna Maria Lee',x'00',1,1,1)`)
	trashExec(t, a, `INSERT INTO faces(download_id,x,y,w,h,embedding,person_id) VALUES(4,1,1,9,9,x'00',12)`)
	call("POST", "/api/albums", `{"name":"Her","search":{"person":"Anna Maria"}}`, 200)
	album := func() string {
		one := call("GET", "/api/albums", "", 200)["albums"].([]any)[0].(map[string]any)
		return fmt.Sprint(one["count"], one["search"])
	}
	if got := album(); got != "3 map[person:Anna Maria q:Anna Maria]" {
		t.Fatal(got)
	}
	call("PATCH", "/api/ai/people/11", `{"label":"Ann"}`, 200)
	if got := album(); got != "3 map[person:Ann q:Ann]" {
		t.Fatal(got)
	}
	// Somebody who gets the name of another does not bring them along.
	call("PATCH", "/api/ai/people/11", `{"label":"Anna Maria Lee"}`, 200)
	if got := trashText(t, a, `SELECT json_extract(spec,'$.when.people') FROM tgdl_automations ORDER BY id`); got != "[\"Ann\"]\n[\"Ann\",\"Ben Ho\"]" {
		t.Fatal(got)
	}
	if got := album(); got != "0 map[person:Ann q:Ann]" {
		t.Fatal(got)
	}
	call("PATCH", "/api/ai/people/11", `{"label":""}`, 200)
	first := call("GET", "/api/automations", "", 200)["automations"].([]any)[0].(map[string]any)
	if first["problem"] != "people" {
		t.Fatal(first)
	}
}
