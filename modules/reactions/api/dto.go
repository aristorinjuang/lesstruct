package api

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	reactiondomain "github.com/aristorinjuang/lesstruct/modules/reactions/domain"
)

// ErrInvalidCursor is returned when the reading-list cursor cannot be parsed.
var ErrInvalidCursor = errors.New("invalid cursor")

func newSummaryResponse(summary *reactiondomain.Summary) SummaryResponse {
	resp := SummaryResponse{
		Claps:    summary.Claps,
		Clappers: summary.Clappers,
		MaxClaps: summary.MaxClaps,
	}
	if summary.Viewer != nil {
		resp.Viewer = &ViewerStateResponse{
			Claps:     summary.Viewer.Claps,
			ReadLater: summary.Viewer.ReadLater,
		}
	}
	return resp
}

func newReadLaterItemResponse(item reactiondomain.MarkedItem) ReadLaterItemResponse {
	return ReadLaterItemResponse{
		ContentID: item.ContentID,
		Slug:      item.Slug,
		Title:     item.Title,
		Excerpt:   item.Excerpt,
		ImageURL:  item.ImageURL,
		Language:  item.Language,
		PostType:  item.PostType,
		MarkedAt:  item.MarkedAt.UTC().Format(time.RFC3339),
	}
}

func newReadLaterListResponse(items []reactiondomain.MarkedItem) []ReadLaterItemResponse {
	out := make([]ReadLaterItemResponse, 0, len(items))
	for _, item := range items {
		out = append(
			out,
			newReadLaterItemResponse(item),
		)
	}
	return out
}

// ClapRequest is the browser clap payload. Count is a pointer so an omitted
// field (nil) can be distinguished from an explicit zero: omitted defaults to
// 1, while an explicit 0 is rejected by the domain's 1..MaxClapsPerRequest
// validation.
type ClapRequest struct {
	Count *int `json:"count"`
}

// SummaryResponse is the API-facing reaction summary.
type SummaryResponse struct {
	Claps    int                  `json:"claps"`
	Clappers int                  `json:"clappers"`
	MaxClaps int                  `json:"maxClaps"`
	Viewer   *ViewerStateResponse `json:"viewer,omitempty"`
}

// ViewerStateResponse is the reader's own gesture state.
type ViewerStateResponse struct {
	Claps     int  `json:"claps"`
	ReadLater bool `json:"readLater"`
}

// ReadLaterItemResponse is one reading-list entry.
type ReadLaterItemResponse struct {
	ContentID int    `json:"contentId"`
	Slug      string `json:"slug"`
	Title     string `json:"title"`
	Excerpt   string `json:"excerpt"`
	ImageURL  string `json:"imageUrl"`
	Language  string `json:"language"`
	PostType  string `json:"postType"`
	MarkedAt  string `json:"markedAt"`
}

// EncodeCursor produces the opaque reading-list cursor for the given mark
// time and content ID.
func EncodeCursor(readLaterAt int64, contentID int) string {
	raw := fmt.Sprintf("%d:%d", readLaterAt, contentID)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// DecodeCursor inverts EncodeCursor. An empty cursor means the first page.
func DecodeCursor(cursor string) (int64, int, error) {
	if cursor == "" {
		return 0, 0, nil
	}
	decoded, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, 0, ErrInvalidCursor
	}
	left, right, ok := strings.Cut(string(decoded), ":")
	if !ok {
		return 0, 0, ErrInvalidCursor
	}
	readLaterAt, err := strconv.ParseInt(left, 10, 64)
	if err != nil || readLaterAt <= 0 {
		return 0, 0, ErrInvalidCursor
	}
	contentID, err := strconv.Atoi(right)
	if err != nil || contentID <= 0 {
		return 0, 0, ErrInvalidCursor
	}
	return readLaterAt, contentID, nil
}
