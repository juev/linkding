package httpserver

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/juev/linkding/internal/auth"
	"github.com/juev/linkding/internal/bookmarks"
	"github.com/juev/linkding/internal/config"
	"github.com/juev/linkding/internal/store"
)

func TestBookmarkFavorites(t *testing.T) {
	ctx := context.Background()
	cfg := config.Config{DBEngine: "sqlite", DataDir: t.TempDir(), ContextPath: "links/", DisableBackgroundTasks: true}
	db, err := store.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(ctx, db, cfg.DBEngine); err != nil {
		t.Fatal(err)
	}
	users := auth.NewRepository(db, cfg.DBEngine)
	newUser := func(name string) (int64, string) {
		t.Helper()
		user, err := users.CreateUser(ctx, auth.NewUser{Username: name, Password: "password"})
		if err != nil {
			t.Fatal(err)
		}
		session, err := users.CreateSession(ctx, user.ID, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return user.ID, session
	}
	alice, aliceSession := newUser("alice")
	bob, bobSession := newUser("bob")
	if _, err := db.ExecContext(ctx, `UPDATE bookmarks_userprofile SET enable_sharing=true, enable_public_sharing=true, items_per_page=1 WHERE user_id=?`, alice); err != nil {
		t.Fatal(err)
	}
	repo := bookmarks.NewRepository(db, cfg.DBEngine)
	create := func(owner int64, input bookmarks.CreateInput) int64 {
		t.Helper()
		item, _, err := repo.CreateOrUpdateData(ctx, owner, input)
		if err != nil {
			t.Fatal(err)
		}
		return item.ID
	}
	one := create(alice, bookmarks.CreateInput{URL: "https://a.example", Title: "Alpha", Shared: true, TagNames: []string{"first"}})
	two := create(alice, bookmarks.CreateInput{URL: "https://b.example", Title: "Beta", IsArchived: true, TagNames: []string{"second"}})
	plain := create(alice, bookmarks.CreateInput{URL: "https://c.example", Title: "Gamma"})
	foreign := create(bob, bookmarks.CreateInput{URL: "https://d.example", Title: "Delta"})
	csrf, err := auth.NewCSRFSecret()
	if err != nil {
		t.Fatal(err)
	}
	handler := New(db, cfg, t.TempDir())
	request := func(method, path, session string, form url.Values, accept string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/links/"+path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Accept", accept)
		if session != "" {
			r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: session})
		}
		r.AddCookie(&http.Cookie{Name: auth.CSRFCookieName, Value: csrf})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	get := func(path, session string) *httptest.ResponseRecorder {
		return request(http.MethodGet, "bookmarks"+path, session, nil, "")
	}
	post := func(path, session, action string, id int64, withCSRF bool, accept string) *httptest.ResponseRecorder {
		form := url.Values{action: {fmt.Sprint(id)}}
		if withCSRF {
			form.Set("csrfmiddlewaretoken", csrf)
		}
		return request(http.MethodPost, "bookmarks"+path, session, form, accept)
	}
	check := func(w *httptest.ResponseRecorder, code int, present, absent string) {
		t.Helper()
		body := w.Body.String()
		if w.Code != code || present != "" && !strings.Contains(body, present) || absent != "" && strings.Contains(body, absent) {
			t.Fatalf("got HTTP %d; expected HTTP %d with %q and without %q", w.Code, code, present, absent)
		}
	}
	row := func(id int64) string { return fmt.Sprintf(`data-bookmark-id="%d"`, id) }
	menu := `href="/links/bookmarks/favorites" class="menu-link">Favorites</a>`
	active := get("?q=Alpha", aliceSession)
	check(active, 200, `name="favorite"`, `name="unfavorite"`)
	if n := strings.Count(active.Body.String(), menu); n != 2 {
		t.Fatalf("Favorites menu must be available on desktop and mobile; got %d links", n)
	}
	check(get("/favorites", aliceSession), 200, "No favorites to show", row(plain))
	check(get("/favorites", ""), 302, "", row(one))
	check(post("/action", aliceSession, "favorite", one, false, ""), 403, "", "")
	check(post("/action", aliceSession, "favorite", foreign, true, ""), 404, "", "")
	check(get("/favorites", bobSession), 200, "No favorites to show", row(foreign))

	apiPath := fmt.Sprintf("api/bookmarks/%d/", one)
	const feedPath = "feeds/shared"
	apiBefore := request(http.MethodGet, apiPath, aliceSession, nil, "application/json")
	feedBefore := request(http.MethodGet, feedPath, "", nil, "")
	check(apiBefore, 200, `"title":"Alpha"`, `"is_favorite"`)
	check(feedBefore, 200, `<title>Alpha</title>`, "")
	add := post("/action?q=Alpha", aliceSession, "favorite", one, true, "")
	check(add, 302, "", "")
	if add.Header().Get("Location") != "/links/bookmarks?q=Alpha" {
		t.Fatalf("favorite redirected to %q", add.Header().Get("Location"))
	}
	check(post("/action", aliceSession, "favorite", one, true, ""), 302, "", "")
	check(post("/archived/action", aliceSession, "favorite", two, true, ""), 302, "", "")
	check(get("?q=Alpha", aliceSession), 200, `name="unfavorite"`, "")
	check(get("/archived", aliceSession), 200, row(two), row(one))
	check(get("?q=Gamma", aliceSession), 200, row(plain), row(two))
	check(get("/shared", bobSession), 200, row(one), `name="unfavorite"`)
	check(get("/shared", ""), 200, row(one), `name="unfavorite"`)
	check(get("/favorites", bobSession), 200, "No favorites to show", row(one))
	check(get(fmt.Sprintf("/favorites?details=%d", one), bobSession), 200, "No favorites to show", `class="modal active bookmark-details"`)
	check(get(fmt.Sprintf("/favorites?details=%d", one), aliceSession), 200, `class="modal active bookmark-details"`, "")
	if apiAfter := request(http.MethodGet, apiPath, aliceSession, nil, "application/json"); apiAfter.Code != 200 || apiAfter.Body.String() != apiBefore.Body.String() {
		t.Fatal("favoriting modified the existing bookmark API response")
	}
	if feedAfter := request(http.MethodGet, feedPath, "", nil, ""); feedAfter.Code != 200 || feedAfter.Body.String() != feedBefore.Body.String() {
		t.Fatal("favoriting modified the public shared feed")
	}

	firstPage := get("/favorites?sort=title_asc", aliceSession)
	check(firstPage, 200, row(one), row(two))
	check(firstPage, 200, `href="/links/bookmarks/favorites?sort=title_asc&amp;page=2"`, row(plain))
	check(get("/favorites?sort=title_asc&page=2", aliceSession), 200, row(two), row(one))
	check(get("/favorites?q=%23second", aliceSession), 200, row(two), row(one))
	check(get("/favorites?q=Gamma", aliceSession), 200, "No favorites to show", row(plain))
	bulk := url.Values{"bulk_execute": {""}, "bulk_action": {"bulk_read"}, "bulk_select_across": {"on"}, "csrfmiddlewaretoken": {csrf}}
	check(request(http.MethodPost, "bookmarks/favorites/action", aliceSession, bulk, ""), 400, "View does not support bulk actions", "")

	const turbo = "text/vnd.turbo-stream.html"
	remove := post("/favorites/action?sort=title_asc&page=2", aliceSession, "unfavorite", two, true, turbo)
	check(remove, 200, row(one), row(two))
	if remove.Header().Get("Content-Type") != turbo {
		t.Fatalf("expected Turbo Stream response, got %q", remove.Header().Get("Content-Type"))
	}
	check(post("/favorites/action", aliceSession, "unfavorite", one, true, turbo), 200, "No favorites to show", row(one))
	check(get("/favorites", aliceSession), 200, "No favorites to show", row(one))
	check(get("/archived", aliceSession), 200, row(two), `name="unfavorite"`)
}
