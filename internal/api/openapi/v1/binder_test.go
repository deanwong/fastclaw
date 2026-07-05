package v1

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRequestBinderPageUsesPageNoAndPageSize(t *testing.T) {
	req := httptest.NewRequest("GET", "/v1/agents?pageno=3&pagesize=20", nil)
	page, err := bindRequest(req).Page()
	if err != nil {
		t.Fatalf("Page: %v", err)
	}
	if page.PageNo != 3 || page.PageSize != 20 || page.Offset != 40 || page.Limit != 20 {
		t.Fatalf("page = %+v, want pageno 3 pagesize 20 offset 40 limit 20", page)
	}
}

func TestRequestBinderPageSupportsLegacyOffsetAndLimit(t *testing.T) {
	req := httptest.NewRequest("GET", "/v1/agents?offset=-5&limit=500", nil)
	page, err := bindRequest(req).Page()
	if err != nil {
		t.Fatalf("Page: %v", err)
	}
	if page.PageNo != 1 || page.PageSize != 200 || page.Offset != 0 || page.Limit != 200 {
		t.Fatalf("page = %+v, want pageno 1 pagesize 200 offset 0 limit 200", page)
	}
}

func TestRequestBinderCursorPage(t *testing.T) {
	req := httptest.NewRequest("GET", "/v1/messages?cursor=42&limit=10&order=created_asc&include_internal=true", nil)
	page, err := bindRequest(req).CursorPage("created_desc")
	if err != nil {
		t.Fatalf("CursorPage: %v", err)
	}
	if page.Cursor != "42" || page.Limit != 10 || page.Order != "created_asc" || !page.IncludeInternal {
		t.Fatalf("cursor page = %+v", page)
	}
}

func TestRequestBinderRejectsInvalidBool(t *testing.T) {
	req := httptest.NewRequest("GET", "/v1/messages?include_internal=maybe", nil)
	if _, err := bindRequest(req).CursorPage("created_desc"); err == nil {
		t.Fatal("CursorPage accepted invalid bool")
	}
}

func TestRequestBinderJSON(t *testing.T) {
	req := httptest.NewRequest("POST", "/v1/agents", strings.NewReader(`{"name":"Agent"}`))
	var body struct {
		Name string `json:"name"`
	}
	if err := bindRequest(req).JSON(&body); err != nil {
		t.Fatalf("JSON: %v", err)
	}
	if body.Name != "Agent" {
		t.Fatalf("body.Name = %q", body.Name)
	}
}
