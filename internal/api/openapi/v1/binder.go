package v1

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

type RequestBinder struct {
	r *http.Request
}

func bindRequest(r *http.Request) RequestBinder {
	return RequestBinder{r: r}
}

func (b RequestBinder) Path(name string) string {
	return strings.TrimSpace(b.r.PathValue(name))
}

func (b RequestBinder) QueryString(name, def string) string {
	v := strings.TrimSpace(b.r.URL.Query().Get(name))
	if v == "" {
		return def
	}
	return v
}

func (b RequestBinder) QueryBool(name string, def bool) (bool, error) {
	raw := strings.TrimSpace(b.r.URL.Query().Get(name))
	if raw == "" {
		return def, nil
	}
	switch strings.ToLower(raw) {
	case "1", "true", "yes":
		return true, nil
	case "0", "false", "no":
		return false, nil
	default:
		return false, fmt.Errorf("invalid boolean query %q", name)
	}
}

func (b RequestBinder) QueryInt(name string, def, min, max int) (int, error) {
	raw := strings.TrimSpace(b.r.URL.Query().Get(name))
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("invalid integer query %q", name)
	}
	if n < min {
		n = min
	}
	if max > 0 && n > max {
		n = max
	}
	return n, nil
}

func (b RequestBinder) JSON(dst any) error {
	return json.NewDecoder(b.r.Body).Decode(dst)
}

type PageQuery struct {
	PageNo   int
	PageSize int
	Offset   int
	Limit    int
}

func (b RequestBinder) Page() (PageQuery, error) {
	q := b.r.URL.Query()
	if _, hasPageNo := q["pageno"]; hasPageNo || q.Has("pagesize") {
		pageNo, err := b.QueryInt("pageno", 1, 1, 0)
		if err != nil {
			return PageQuery{}, err
		}
		pageSize, err := b.QueryInt("pagesize", 50, 1, 200)
		if err != nil {
			return PageQuery{}, err
		}
		return PageQuery{
			PageNo:   pageNo,
			PageSize: pageSize,
			Offset:   (pageNo - 1) * pageSize,
			Limit:    pageSize,
		}, nil
	}
	offset, err := b.QueryInt("offset", 0, 0, 0)
	if err != nil {
		return PageQuery{}, err
	}
	limit, err := b.QueryInt("limit", 50, 1, 200)
	if err != nil {
		return PageQuery{}, err
	}
	return PageQuery{
		PageNo:   offset/limit + 1,
		PageSize: limit,
		Offset:   offset,
		Limit:    limit,
	}, nil
}

type CursorQuery struct {
	Cursor          string
	Limit           int
	Order           string
	IncludeInternal bool
}

func (b RequestBinder) CursorPage(defaultOrder string) (CursorQuery, error) {
	limit, err := b.QueryInt("limit", 50, 1, 200)
	if err != nil {
		return CursorQuery{}, err
	}
	includeInternal, err := b.QueryBool("include_internal", false)
	if err != nil {
		return CursorQuery{}, err
	}
	return CursorQuery{
		Cursor:          b.QueryString("cursor", ""),
		Limit:           limit,
		Order:           b.QueryString("order", defaultOrder),
		IncludeInternal: includeInternal,
	}, nil
}
