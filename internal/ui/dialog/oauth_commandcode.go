package dialog

import (
	"context"
	"fmt"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	tea "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ui/v2"
	commandcodeoauth "github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth/commandcode"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/common"
)

// NewOAuthCommandCode opens the dialog driving Command Code's browser loopback
// sign-in. Like ChatGPT's flow there is no device code: the browser returns to
// a local callback, so the dialog shows only a sign-in link. The result is a
// plain, non-expiring API key (carried as a Credential, not an OAuth token).
func NewOAuthCommandCode(
	com *common.Common,
	isOnboarding bool,
	provider catwalk.Provider,
	model config.SelectedModel,
	modelType config.SelectedModelType,
) (*OAuth, tea.Cmd) {
	return newOAuth(com, isOnboarding, provider, model, modelType, &OAuthCommandCode{})
}

type OAuthCommandCode struct {
	session    *commandcodeoauth.Session
	cancelFunc func()
}

var _ OAuthProvider = (*OAuthCommandCode)(nil)

func (m *OAuthCommandCode) name() string {
	return "Command Code"
}

func (m *OAuthCommandCode) initiateAuth() tea.Msg {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	session, err := commandcodeoauth.Start(ctx)
	if err != nil {
		return ActionOAuthErrored{Error: fmt.Errorf("failed to start Command Code sign-in: %w", err)}
	}
	m.session = session

	return ActionInitiateOAuth{
		// No device code: the browser comes back to the loopback callback.
		DeviceCode:      "",
		UserCode:        "",
		VerificationURL: session.AuthURL(),
		ExpiresIn:       10 * 60,
		Interval:        0,
	}
}

func (m *OAuthCommandCode) startPolling(_ string, expiresIn int) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(expiresIn)*time.Second)
		m.cancelFunc = cancel

		creds, err := m.session.Wait(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil // cancelled, don't report error.
			}
			return ActionOAuthErrored{Error: err}
		}

		return ActionCompleteOAuth{Credential: creds.APIKey}
	}
}

func (m *OAuthCommandCode) stopPolling() tea.Msg {
	if m.cancelFunc != nil {
		m.cancelFunc()
	}
	if m.session != nil {
		m.session.Close()
	}
	return nil
}
