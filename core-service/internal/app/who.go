package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
)

// Who is in a file, by the names people got on the page of faces. Numbers of
// people change when faces are grouped anew, names do not, so whatever refers
// to somebody does it by name.

type namedPerson struct {
	id    int64
	name  string
	words []string // of the name, folded
}

func foldName(name string) []string { return strings.Fields(strings.ToLower(name)) }

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func namedPeople(ctx context.Context, db querier) ([]namedPerson, error) {
	rows, err := db.QueryContext(ctx, `SELECT id,label FROM people WHERE TRIM(COALESCE(label,''))<>'' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []namedPerson
	for rows.Next() {
		var p namedPerson
		if err := rows.Scan(&p.id, &p.name); err != nil {
			return nil, err
		}
		p.words = foldName(p.name)
		all = append(all, p)
	}
	return all, rows.Err()
}

// showing is the condition for files that show one of these people.
func showing(column string, ids []int64) (string, []any) {
	raw, _ := json.Marshal(append([]int64{}, ids...))
	return column + ` IN (SELECT download_id FROM faces WHERE person_id IN (SELECT value FROM json_each(?)))`, []any{string(raw)}
}

// peopleCalled are those with one of the names.
func peopleCalled(all []namedPerson, names ...string) []int64 {
	var ids []int64
	for _, p := range all {
		if slices.ContainsFunc(names, func(n string) bool { return slices.Equal(foldName(n), p.words) }) {
			ids = append(ids, p.id)
		}
	}
	return ids
}

// peopleLike are those with a name that has a word, or several in a row,
// beginning like the term of a search.
func peopleLike(all []namedPerson, term string) []int64 {
	words := foldName(term)
	if len(words) == 0 {
		return nil
	}
	var ids []int64
	last := len(words) - 1
	for _, p := range all {
		for i := 0; i+last < len(p.words); i++ {
			if slices.Equal(p.words[i:i+last], words[:last]) && strings.HasPrefix(p.words[i+last], words[last]) {
				ids = append(ids, p.id)
				break
			}
		}
	}
	return ids
}

// peopleIn takes full names out of a search: "Anna at the beach" is about
// Anna, and about "at the beach". Longer names go first.
func peopleIn(all []namedPerson, search string) (who [][]int64, rest string) {
	words := strings.Fields(search)
	folded := foldName(search)
	if len(words) != len(folded) {
		return nil, search
	}
	sorted := slices.Clone(all)
	slices.SortStableFunc(sorted, func(a, b namedPerson) int { return len(b.words) - len(a.words) })
	for _, p := range sorted {
		for i := 0; i+len(p.words) <= len(folded); i++ {
			if slices.Equal(folded[i:i+len(p.words)], p.words) {
				who = append(who, peopleCalled(all, p.name))
				folded, words = slices.Delete(folded, i, i+len(p.words)), slices.Delete(words, i, i+len(p.words))
				break
			}
		}
	}
	return who, strings.Join(words, " ")
}

// peopleAlbums lists everybody with a name and how many files show them, those
// with the most files first. id is the group of faces to take a picture from.
func (a *App) peopleAlbums(ctx context.Context) ([]map[string]any, error) {
	all, err := namedPeople(ctx, a.db.Reader)
	if err != nil {
		return nil, err
	}
	list, seen := []map[string]any{}, map[string]bool{}
	for _, p := range all {
		key := strings.Join(p.words, " ")
		if seen[key] {
			continue
		}
		seen[key] = true
		ids := peopleCalled(all, p.name)
		where, args := showing("id", ids)
		var count int64
		if err := a.db.Reader.QueryRowContext(ctx, `SELECT COUNT(*) FROM downloads WHERE `+where, args...).Scan(&count); err != nil {
			return nil, err
		}
		if count > 0 {
			list = append(list, map[string]any{"id": p.id, "name": p.name, "count": count})
		}
	}
	slices.SortStableFunc(list, func(a, b map[string]any) int { return int(b["count"].(int64) - a["count"].(int64)) })
	return list, nil
}
