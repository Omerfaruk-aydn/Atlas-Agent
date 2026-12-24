package secops

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestKnowledgeSearchAndRead(t *testing.T) {
	t.Parallel()
	all := Topics()
	require.GreaterOrEqual(t, len(all), 40)
	seen := map[string]bool{}
	for _, topic := range all {
		require.NotEmpty(t, topic.ID)
		require.NotEmpty(t, topic.Title)
		require.NotEmpty(t, topic.Summary)
		require.False(t, seen[topic.ID], topic.ID)
		seen[topic.ID] = true
	}

	results := SearchTopics("sql enjeksiyon", 5)
	require.NotEmpty(t, results)
	require.Equal(t, "sql-injection", results[0].ID)

	results = SearchTopics("ssrf", 5)
	require.NotEmpty(t, results)
	require.Equal(t, "ssrf", results[0].ID)

	results = SearchTopics("zzzz-no-such-topic", 5)
	require.Empty(t, results)

	topic, ok := FindTopic("XSS")
	require.True(t, ok)
	require.Equal(t, "xss", topic.ID)
	require.NotEmpty(t, topic.Checks)
	require.NotEmpty(t, topic.Validation)
	require.NotEmpty(t, topic.OWASP)
	require.NotEmpty(t, topic.Payloads)

	_, ok = FindTopic("missing")
	require.False(t, ok)
}
