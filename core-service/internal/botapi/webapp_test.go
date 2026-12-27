package botapi

import (
	"strings"
	"testing"
)

// Signed by Telegram itself; the example of github.com/telegram-mini-apps.
func TestOpenedBy(t *testing.T) {
	const token = "5768337691:AAH5YkoiEuPk8-FZa32hStHTqXiLPtAEhx8"
	const data = "query_id=AAHdF6IQAAAAAN0XohDhrOrc&user=%7B%22id%22%3A279058397%2C%22first_name%22%3A%22Vladislav%22%2C%22last_name%22%3A%22Kibenko%22%2C%22username%22%3A%22vdkfrost%22%2C%22language_code%22%3A%22ru%22%2C%22is_premium%22%3Atrue%7D&auth_date=1662771648&hash=c501b71e775f74ce10e377dea85a7ea24ecd640b223ea86dfe453e0eaed2e2b2"
	if got, ok := OpenedBy(token, data); !ok || got.UserID != 279058397 || got.At.Unix() != 1662771648 {
		t.Fatal(got, ok)
	}
	for name, bad := range map[string][2]string{
		"another bot":    {"5768337691:AAH5YkoiEuPk8-FZa32hStHTqXiLPtAEhx9", data},
		"another person": {token, strings.Replace(data, "279058397", "279058398", 1)},
		"a later time":   {token, strings.Replace(data, "1662771648", "1662771649", 1)},
		"a second user":  {token, data + "&user=%7B%22id%22%3A1%7D"},
		"something more": {token, data + "&more=1"},
		"no signature":   {token, data[:strings.Index(data, "&hash")]},
		"nothing":        {token, ""},
	} {
		if _, ok := OpenedBy(bad[0], bad[1]); ok {
			t.Error(name, "was accepted")
		}
	}
}
