package service

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestDeviceNativeSessionIDs_PerSessionStableAndDistinct(t *testing.T) {
	account := newTestOAuthAccount(4401, map[string]any{codexFingerprintModeExtraKey: string(codexFingerprintDevice)})

	ids1a := resolveCodexFingerprintIDs(account, "session-local-A", codexFingerprintDevice)
	ids1b := resolveCodexFingerprintIDs(account, "session-local-A", codexFingerprintDevice)
	ids2 := resolveCodexFingerprintIDs(account, "session-local-B", codexFingerprintDevice)
	require.NotNil(t, ids1a)
	require.NotNil(t, ids1b)
	require.NotNil(t, ids2)

	// installation_id is account-fixed across sessions.
	require.Equal(t, ids1a.installationID, ids2.installationID)
	require.NotEmpty(t, ids1a.installationID)

	// Same local session derives a stable pseudonymous session UUID.
	require.Equal(t, ids1a.sessionID, ids1b.sessionID)
	require.NotEqual(t, "session-local-A", ids1a.sessionID)
	require.Equal(t, ids1a.threadID, ids1a.sessionID)
	require.Equal(t, ids1a.sessionID+":0", ids1a.windowID)

	// Different local sessions derive different session UUIDs.
	require.NotEqual(t, ids1a.sessionID, ids2.sessionID)
	require.NotEqual(t, ids1a.windowID, ids2.windowID)

	// turn_id is freshly generated per request (UUIDv7).
	require.NotEqual(t, ids1a.turnID, ids1b.turnID)
	parsedTurn, err := uuid.Parse(ids1a.turnID)
	require.NoError(t, err)
	require.Equal(t, uuid.Version(7), parsedTurn.Version())

	// Missing client session falls back to a non-empty account-stable session ID.
	idsDefA := resolveCodexFingerprintIDs(account, "", codexFingerprintDevice)
	idsDefB := resolveCodexFingerprintIDs(account, "   ", codexFingerprintDevice)
	require.NotNil(t, idsDefA)
	require.NotNil(t, idsDefB)
	require.NotEmpty(t, idsDefA.sessionID)
	require.Equal(t, idsDefA.sessionID, idsDefB.sessionID)
}

func TestDeviceNativeSessionIDs_UsesBodySessionWhenHeaderMissing(t *testing.T) {
	account := newTestOAuthAccount(4405, map[string]any{codexFingerprintModeExtraKey: string(codexFingerprintDevice)})
	bodyA := resolveCodexFingerprintIDsFromRequestWithBody(account, http.Header{}, "body-session-A")
	bodyB := resolveCodexFingerprintIDsFromRequestWithBody(account, http.Header{}, "body-session-B")
	require.NotNil(t, bodyA)
	require.NotNil(t, bodyB)
	require.NotEqual(t, bodyA.sessionID, bodyB.sessionID)
	require.Equal(t, bodyA.sessionID, bodyA.threadID)
	require.Equal(t, bodyB.sessionID, bodyB.threadID)
}

func TestDeviceNativeHeaders_StrictNativeShape(t *testing.T) {
	account := newTestOAuthAccount(4402, map[string]any{codexFingerprintModeExtraKey: string(codexFingerprintDevice)})
	ids := resolveCodexFingerprintIDs(account, "session-dsh-raw-123", codexFingerprintDevice)
	require.NotNil(t, ids)

	h := http.Header{}
	h.Set("User-Agent", "OpenAI/JS custom-dsh-agent")
	h.Set("Originator", "custom-dsh")
	h.Set("session_id", "client-underscore-session")
	h.Set("Session_id", "client-mixed-session")
	h.Set("Session-Id", "session-dsh-raw-123")
	h.Set("thread_id", "client-underscore-thread")
	h.Set("Conversation_id", "client-conversation")
	h.Set("conversation-id", "client-conversation-hyphen")
	h.Set("Conversation-Id", "client-conversation-title")
	h.Set("x-codex-installation-id", "client-installation")
	h.Set("x-codex-turn-metadata", `{"sandbox":"workspace-write","session_id":"client-raw"}`)

	applyCodexFingerprintHeaders(h, ids)

	// Native headers present with converged per-session values.
	require.Equal(t, ids.sessionID, h.Get("session-id"))
	require.Equal(t, ids.threadID, h.Get("thread-id"))
	require.Equal(t, ids.threadID, h.Get("x-client-request-id"))
	require.Equal(t, ids.windowID, h.Get("x-codex-window-id"))
	require.Equal(t, ids.installationID, h.Get("x-codex-installation-id"))
	require.Equal(t, "text/event-stream", h.Get("accept"))

	// Non-native headers are absent both under canonical and literal map keys.
	for _, badKey := range []string{"Session_id", "session_id", "thread_id", "Thread_id", "Conversation_id", "conversation_id", "conversation-id", "Conversation-Id"} {
		_, exists := h[badKey]
		require.Falsef(t, exists, "header map key %q must not be present", badKey)
	}

	// Canonical keys exist with expected names.
	for _, canonicalKey := range []string{"Session-Id", "Thread-Id", "X-Client-Request-Id", "X-Codex-Window-Id", "X-Codex-Installation-Id", "X-Codex-Turn-Metadata"} {
		require.Contains(t, h, canonicalKey)
	}

	// x-codex-turn-metadata JSON matches converged IDs and preserves extra client fields.
	var tm map[string]any
	require.NoError(t, json.Unmarshal([]byte(h.Get("x-codex-turn-metadata")), &tm))
	require.Equal(t, ids.installationID, tm["installation_id"])
	require.Equal(t, ids.sessionID, tm["session_id"])
	require.Equal(t, ids.threadID, tm["thread_id"])
	require.Equal(t, ids.turnID, tm["turn_id"])
	require.Equal(t, ids.windowID, tm["window_id"])
	require.EqualValues(t, ids.turnStartedAtUnixMs, tm["turn_started_at_unix_ms"])
	require.Equal(t, "workspace-write", tm["sandbox"])

	// No raw client session identifiers appear anywhere in headers.
	hBytes, err := json.Marshal(h)
	require.NoError(t, err)
	serialized := string(hBytes)
	require.NotContains(t, serialized, "session-dsh-raw-123")
	require.NotContains(t, serialized, "client-underscore-session")
	require.NotContains(t, serialized, "client-conversation")
	require.NotContains(t, serialized, "client-installation")
}

func TestDeviceNativeClientMetadata_MapAndRawEquivalence(t *testing.T) {
	account := newTestOAuthAccount(4403, map[string]any{codexFingerprintModeExtraKey: string(codexFingerprintDevice)})

	for _, rawBody := range [][]byte{
		[]byte(`{"model":"gpt-6.3-astra","input":[],"prompt_cache_key":"session-dsh-original-xyz"}`),
		[]byte(`{"model":"gpt-6.3-astra","input":[]}`),
		[]byte(`{"model":"gpt-6.3-astra","input":[],"client_metadata":{"session_id":"body-sess","trace":"keep"}}`),
	} {
		idsMap := resolveCodexFingerprintIDs(account, "session-dsh-original-xyz", codexFingerprintDevice)
		idsRaw := cloneCodexFingerprintIDsForTest(idsMap)

		var mapBody map[string]any
		require.NoError(t, json.Unmarshal(rawBody, &mapBody))
		require.True(t, applyCodexFingerprintClientMetadata(mapBody, idsMap))

		rawOut, changedRaw, err := applyCodexFingerprintClientMetadataRaw(rawBody, idsRaw)
		require.NoError(t, err)
		require.True(t, changedRaw)
		var rawDecoded map[string]any
		require.NoError(t, json.Unmarshal(rawOut, &rawDecoded))

		require.Equal(t, mapBody, rawDecoded)
		require.Equal(t, idsMap.sessionID, mapBody["prompt_cache_key"])
		require.Equal(t, idsMap.sessionID, rawDecoded["prompt_cache_key"])

		cm, ok := mapBody["client_metadata"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, idsMap.installationID, cm["x-codex-installation-id"])
		require.Equal(t, idsMap.sessionID, cm["session_id"])
		require.Equal(t, idsMap.threadID, cm["thread_id"])
		require.Equal(t, idsMap.turnID, cm["turn_id"])
		require.Equal(t, idsMap.windowID, cm["x-codex-window-id"])
		require.Equal(t, resolveCodexOutboundIdentity("").originator, cm["originator"])

		embeddedStr, ok := cm["x-codex-turn-metadata"].(string)
		require.True(t, ok, "client_metadata.x-codex-turn-metadata must be a JSON string")
		var embedded map[string]any
		require.NoError(t, json.Unmarshal([]byte(embeddedStr), &embedded))
		require.Equal(t, idsMap.installationID, embedded["installation_id"])
		require.Equal(t, idsMap.sessionID, embedded["session_id"])
		require.Equal(t, idsMap.threadID, embedded["thread_id"])
		require.Equal(t, idsMap.turnID, embedded["turn_id"])
		require.Equal(t, idsMap.windowID, embedded["window_id"])
		require.EqualValues(t, idsMap.turnStartedAtUnixMs, embedded["turn_started_at_unix_ms"])

		// Raw original session strings must not survive in metadata or prompt_cache_key.
		require.NotContains(t, string(rawOut), "session-dsh-original-xyz")
		require.NotContains(t, string(rawOut), "body-sess")
	}
}

func TestNonDeviceModes_UnchangedBehavior(t *testing.T) {
	for _, mode := range []codexFingerprintMode{codexFingerprintSession, codexFingerprintFull} {
		account := newTestOAuthAccount(4404, map[string]any{codexFingerprintModeExtraKey: string(mode)})
		ids := resolveCodexFingerprintIDs(account, "client-sess", mode)
		require.NotNil(t, ids)
		require.Equal(t, resolveConvergedSessionID(account.GetExtraString(codexFingerprintSeedExtraKey)), ids.sessionID)

		h := http.Header{}
		applyCodexFingerprintHeaders(h, ids)
		require.Equal(t, ids.sessionID, h.Get("session-id"))
		require.Equal(t, ids.sessionID, h.Get("session_id"))
	}
}
