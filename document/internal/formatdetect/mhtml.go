package formatdetect

import (
	"errors"
	"fmt"
	"io"

	"go.kenn.io/docbank/document/internal/mhtmlparse"
)

const (
	mhtmlFormatID  = "mhtml"
	mhtmlMediaType = mhtmlparse.MediaType
	maxMHTMLParts  = 10_000
	maxMHTMLDepth  = 16
	maxMHTMLPart   = int64(100 << 20)
	maxMHTMLDetect = maxTextSniffBytes
)

// MHTMLLimits are the structural bounds shared by detection and extraction.
func MHTMLLimits() mhtmlparse.Limits {
	return mhtmlparse.Limits{
		MaxParts: maxMHTMLParts, MaxDepth: maxMHTMLDepth,
		MaxPartBytes: maxMHTMLPart, MaxExpandedBytes: maxZIPExpandedBytesAsInt(),
	}
}

func maxZIPExpandedBytesAsInt() int64 { return int64(maxZIPExpandedBytes) }

// detectMHTML proves an RFC 2557 archive by parsing its whole MIME tree
// within bounds. A header that merely resembles one is not enough.
func detectMHTML(reader io.ReaderAt, size int64) (CandidateFormat, error) {
	if size > maxMHTMLDetect {
		return CandidateFormat{}, errors.New("MHTML archive exceeds the format-detection byte limit")
	}
	content, err := readPrefix(reader, size, maxMHTMLDetect)
	if err != nil {
		return CandidateFormat{}, err
	}
	if _, err := mhtmlparse.Parse(content, MHTMLLimits(), nil); err != nil {
		return CandidateFormat{}, fmt.Errorf("declared MHTML archive is invalid: %w", err)
	}
	format, ok := DetectableFormatByID(mhtmlFormatID)
	if !ok {
		return CandidateFormat{}, errors.New("MHTML is missing from the format catalog")
	}
	return format, nil
}
