package mcp

import (
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestToolAllowlistLimitsTheCatalogToNamedTools(t *testing.T) {
	t.Parallel()
	options := ServerOptions{ToolAllowlist: []string{"search_documents", "get_document", "get_vault_info"}}
	assert.Equal(t, []string{"get_vault_info", "search_documents", "get_document"}, catalogNames(toolCatalog(options)))

	server := NewServerWithOptions(options)
	listed := listCatalogThroughClient(t, server)
	names := make([]string, 0, len(listed.Tools))
	for _, tool := range listed.Tools {
		names = append(names, tool.Name)
	}
	assert.ElementsMatch(t, options.ToolAllowlist, names)
	assert.NotContains(t, names, "docbank_skills")
}

func TestToolAllowlistNeverEnablesWriteTools(t *testing.T) {
	t.Parallel()
	names := catalogNames(toolCatalog(ServerOptions{ToolAllowlist: []string{"start_processing", "search_documents"}}))
	assert.Equal(t, []string{"search_documents"}, names)
	names = catalogNames(toolCatalog(ServerOptions{AllowProcessing: true, ToolAllowlist: []string{"start_processing"}}))
	assert.Equal(t, []string{"start_processing"}, names)
}

func TestEmptyToolAllowlistOffersNothing(t *testing.T) {
	t.Parallel()
	assert.Empty(t, toolCatalog(ServerOptions{ToolAllowlist: []string{}}))
	assert.NotEmpty(t, toolCatalog(ServerOptions{}), "an unset allowlist keeps the default catalog")
}

func TestToolAllowlistRemovesTheRenditionResourceUnlessNamed(t *testing.T) {
	t.Parallel()
	templates := func(options ServerOptions) []*sdkmcp.ResourceTemplate {
		ct, st := sdkmcp.NewInMemoryTransports()
		ss, err := NewServerWithOptions(options).sdk.Connect(t.Context(), st, nil)
		require.NoError(t, err)
		t.Cleanup(func() { assert.NoError(t, ss.Close()) })
		cs, err := sdkmcp.NewClient(testImplementation(), nil).Connect(t.Context(), ct, nil)
		require.NoError(t, err)
		t.Cleanup(func() { assert.NoError(t, cs.Close()) })
		result, err := cs.ListResourceTemplates(t.Context(), nil)
		require.NoError(t, err)
		return result.ResourceTemplates
	}
	assert.NotEmpty(t, templates(ServerOptions{}))
	assert.Empty(t, templates(ServerOptions{ToolAllowlist: []string{"search_documents"}}))
	assert.NotEmpty(t, templates(ServerOptions{ToolAllowlist: []string{"read_rendition_text"}}))
}

func TestToolNamesCoverEveryOptionalFamily(t *testing.T) {
	t.Parallel()
	names := ToolNames()
	for _, want := range []string{"docbank_skills", "search_documents", "start_processing", "render_native_pdf", "create_photo_asset", kataCiteTool.name} {
		assert.Contains(t, names, want)
	}
}

func TestValidateToolAllowlistRejectsUnknownNames(t *testing.T) {
	t.Parallel()
	require.NoError(t, ValidateToolAllowlist(nil))
	require.NoError(t, ValidateToolAllowlist([]string{"search_documents", "start_processing"}))
	err := ValidateToolAllowlist([]string{"search_documents", "serch_documents"})
	require.ErrorContains(t, err, `"serch_documents" is not a Docbank MCP tool`)
}
