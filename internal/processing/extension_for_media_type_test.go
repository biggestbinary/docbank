package processing

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"go.kenn.io/docbank/document"
)

// The spelling chosen for each media type is part of the filename handed to
// providers when the source name is withheld, so it must not drift.
func TestExtensionForMediaTypeTable(t *testing.T) {
	t.Parallel()
	for mediaType, want := range map[string]string{
		"application/pdf": ".pdf",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document": ".docx",
		"application/msword":                               ".doc",
		"application/vnd.oasis.opendocument.text":          ".odt",
		"application/vnd.ms-word.document.macroenabled.12": ".docm",
		"application/rtf":                                  ".rtf",
		"application/vnd.openxmlformats-officedocument.presentationml.presentation": ".pptx",
		"application/vnd.ms-powerpoint":                                             ".ppt",
		"application/vnd.oasis.opendocument.presentation":                           ".odp",
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         ".xlsx",
		"application/vnd.ms-excel":                                                  ".xls",
		"application/vnd.oasis.opendocument.spreadsheet":                            ".ods",
		"application/vnd.visio":                                                     ".vsd",
		"application/vnd.ms-visio.drawing.main+xml":                                 ".vsdx",
		"application/vnd.apple.numbers":                                             ".numbers",
		"text/csv":                                                                  ".csv",
		"multipart/related":                                                         ".mhtml",
		"MULTIPART/Related":                                                         ".mhtml",
		"application/epub+zip":                                                      ".epub",
		"text/plain":                                                                ".txt",
		"text/plain; charset=utf-8":                                                 ".txt",
		"text/markdown":                                                             ".md",
		"text/x-rst":                                                                ".rst",
		"application/x-tex":                                                         ".tex",
		"application/json":                                                          ".json",
		"application/x-ndjson":                                                      ".jsonl",
		"application/xml":                                                           ".xml",
		"application/yaml":                                                          ".yaml",
		"text/x-go":                                                                 ".go",
		"text/x-python":                                                             ".py",
		"text/javascript":                                                           ".js",
		"message/rfc822":                                                            ".eml",
		"image/jpeg":                                                                ".jpg",
		"audio/wav":                                                                 ".wav",
		"audio/x-wav":                                                               ".wav",
		"audio/mpeg":                                                                ".mp3",
		"audio/mp4":                                                                 ".m4a",
		"audio/x-m4a":                                                               ".m4a",
		"video/mp4":                                                                 ".mp4",
		"video/quicktime":                                                           ".mov",
		"application/octet-stream":                                                  ".bin",
		"":                                                                          ".bin",
	} {
		assert.Equal(t, want, extensionForMediaType(mediaType), mediaType)
	}
}

// The format catalog owns the spelling of every format it lists.
func TestExtensionForMediaTypeFollowsFormatCatalog(t *testing.T) {
	t.Parallel()
	for _, format := range document.FormatMetadataCatalog() {
		if len(format.Extensions) == 0 {
			continue
		}
		assert.Equal(t, "."+format.Extensions[0], extensionForMediaType(format.MediaType), format.ID)
	}
}
