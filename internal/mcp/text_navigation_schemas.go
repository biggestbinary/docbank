package mcp

import (
	"math"

	"go.kenn.io/docbank/document"
)

func textCitationObjectSchema() schema {
	properties, required := textCitationProperties()
	return objectSchema(properties, required...)
}

func textSectionRangeSchema() schema {
	return objectSchema(schema{"start": integerSchema(0, math.MaxInt32),
		"end": integerSchema(1, math.MaxInt32)}, "start", "end")
}

// sectionIdentityProperties are the anchor and verification fields of a
// section on the wire. The heading slug is present only when unambiguous.
func sectionIdentityProperties(into schema) (schema, []string) {
	into["anchor_id"] = stringSchema(document.MaxTextAnchorChars)
	into["heading_slug"] = stringSchema(document.MaxTextAnchorChars)
	into["heading_path"] = arraySchema(stringSchema(document.MaxTextOutlineTitleChars), document.MaxTextHeadingDepth)
	into["content_sha256"] = sha256Schema()
	into["line_start"] = integerSchema(1, math.MaxInt32)
	into["line_end"] = integerSchema(1, math.MaxInt32)
	return into, []string{"anchor_id", "heading_path", "content_sha256", "line_start", "line_end"}
}

func textOutlineSchemas() (schema, schema) {
	entryProperties, identity := sectionIdentityProperties(schema{
		"start": integerSchema(0, math.MaxInt32), "end": integerSchema(1, math.MaxInt32),
		"level": integerSchema(0, 6), "title_markdown": stringSchema(document.MaxTextOutlineTitleChars),
		"title_truncated": booleanSchema(),
	})
	entry := objectSchema(entryProperties, append([]string{"start", "end", "level",
		"title_markdown", "title_truncated"}, identity...)...)
	return rootObjectSchema(schema{
			"citation":        textCitationObjectSchema(),
			schemaOffsetField: integerSchema(0, document.MaxTextNavigationHeadings+1),
		}, "citation", schemaOffsetField), rootObjectSchema(withPrivateCache(schema{
			"citation": textCitationObjectSchema(), "document_chars": integerSchema(1, math.MaxInt32),
			"enclosing_section":   textSectionRangeSchema(),
			schemaOffsetField:     integerSchema(0, document.MaxTextNavigationHeadings+1),
			schemaTotalField:      integerSchema(1, document.MaxTextNavigationHeadings+1),
			"sections":            arraySchema(entry, document.TextOutlinePageSize),
			schemaNextOffsetField: integerSchema(1, document.MaxTextNavigationHeadings),
		}), cacheRequired("citation", "document_chars", "enclosing_section",
			schemaOffsetField, schemaTotalField, "sections")...)
}

func textSectionSchemas() (schema, schema) {
	// A section is named by its range or by its anchor: the schema cannot say
	// "one of", so the daemon refuses a request with both or neither.
	pageProperties, identity := sectionIdentityProperties(schema{
		"citation": textCitationObjectSchema(), "section": textSectionRangeSchema(),
		schemaOffsetField: integerSchema(0, math.MaxInt32), "actual_start": integerSchema(0, math.MaxInt32),
		"actual_end": integerSchema(0, math.MaxInt32), schemaNextOffsetField: integerSchema(0, math.MaxInt32),
		"complete": booleanSchema(), "text": stringSchema(document.MaxTextSectionChars),
		"text_sha256": sha256Schema(), "text_bytes": integerSchema(0, 4*document.MaxTextSectionChars),
		"resolved_by": enumSchema(document.SectionResolvedByRange, document.SectionResolvedByAnchor,
			document.SectionResolvedByAlias),
	})
	return rootObjectSchema(schema{
			"citation": textCitationObjectSchema(), "section": textSectionRangeSchema(),
			"anchor_id":               stringSchema(document.MaxTextAnchorChars),
			"expected_content_sha256": sha256Schema(),
			schemaOffsetField:         integerSchema(0, math.MaxInt32),
			"max_chars":               integerSchema(1, document.MaxTextSectionChars),
		}, "citation", schemaOffsetField, "max_chars"), rootObjectSchema(withPrivateCache(pageProperties),
			cacheRequired(append([]string{"citation", "section", schemaOffsetField, "actual_start", "actual_end",
				schemaNextOffsetField, "complete", "text", "text_sha256", "text_bytes", "resolved_by"}, identity...)...)...)
}
