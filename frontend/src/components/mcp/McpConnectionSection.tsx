import { useChatConversationInfo } from '../chat/ChatSurfaceController';
import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Checkbox, Input, Textarea } from '../index';
import { OAuthCallbackFields } from '../credentials/OAuthCallbackFields';
import { OAuthClientFields, OAuthTokenAuthField } from '../credentials/OAuthClientFields';
import { Select } from '../index';
import { useAnnouncer } from '../../hooks/useAnnouncer';
import { useOptionalWorkspacePanel } from '../workspace/WorkspacePanelContext';
import { useWorkspaceStore } from '../../store/workspaceStore';
import { buildVoiceAccessibilityOriginFromTab } from '../../services/voiceAccessibility/types';

type DiscoveryStatus = 'idle' | 'loading' | 'found' | 'partial' | 'not_found' | 'manual';

interface McpConnectionSectionProps {
  oauthManaged?: boolean;
  oauthDCRRegistered?: boolean;
  discoveryCIMDOnly?: boolean;
  oauth2TokenAuthMethod?: string;
  onOAuth2TokenAuthMethodChange?: (value: string) => void;
  transport: string;
  command: string;
  args: string;
  url: string;
  envText: string;
  enabled: boolean;
  autoConnect: boolean;
  preferBridge: boolean;
  authType: string;
  credentialEditor?: ReactNode;
  hasExistingAuth: boolean;
  oauth2ClientId: string;
  oauth2ClientSecret: string;
  oauth2TokenUrl: string;
  oauth2AuthUrl: string;
  oauth2Scopes: string;
  oauth2CallbackPort: string;
  oauth2CallbackHost: string;
  discoveryStatus: DiscoveryStatus;
  discoveryResourceName: string;
  discoveryRegistrationUrl: string;
  onCommandChange: (value: string) => void;
  onArgsChange: (value: string) => void;
  onUrlChange: (value: string) => void;
  onEnvTextChange: (value: string) => void;
  onEnabledChange: (value: boolean) => void;
  onAutoConnectChange: (value: boolean) => void;
  onPreferBridgeChange: (value: boolean) => void;
  onAuthTypeChange: (value: string) => void;
  onOAuth2ClientIdChange: (value: string) => void;
  onOAuth2ClientSecretChange: (value: string) => void;
  onOAuth2TokenUrlChange: (value: string) => void;
  onOAuth2AuthUrlChange: (value: string) => void;
  onOAuth2ScopesChange: (value: string) => void;
  onOAuth2CallbackPortChange: (value: string) => void;
  onOAuth2CallbackHostChange: (value: string) => void;
  onUrlBlur: () => void;
  onManualOverride: () => void;
}

const isHTTPTransport = (transportKind: string) =>
  transportKind === 'streamable' || transportKind === 'sse';

export function McpConnectionSection({
  oauthManaged = false,
  oauthDCRRegistered = false,
  discoveryCIMDOnly = false,
  oauth2TokenAuthMethod = "client_secret_post",
  onOAuth2TokenAuthMethodChange,
  transport,
  command,
  args,
  url,
  envText,
  enabled,
  autoConnect,
  preferBridge,
  authType,
  credentialEditor,
  hasExistingAuth,
  oauth2ClientId,
  oauth2ClientSecret,
  oauth2TokenUrl,
  oauth2AuthUrl,
  oauth2Scopes,
  oauth2CallbackPort,
  oauth2CallbackHost,
  discoveryStatus,
  discoveryResourceName,
  discoveryRegistrationUrl,
  onCommandChange,
  onArgsChange,
  onUrlChange,
  onEnvTextChange,
  onEnabledChange,
  onAutoConnectChange,
  onPreferBridgeChange,
  onAuthTypeChange,
  onOAuth2ClientIdChange,
  onOAuth2ClientSecretChange,
  onOAuth2TokenUrlChange,
  onOAuth2AuthUrlChange,
  onOAuth2ScopesChange,
  onOAuth2CallbackPortChange,
  onOAuth2CallbackHostChange,
  onUrlBlur,
  onManualOverride,
}: McpConnectionSectionProps) {
  const { t } = useTranslation();
  const { announceRequest } = useAnnouncer();
  const workspacePanel = useOptionalWorkspacePanel();
  const workspace = useWorkspaceStore((state) => state.workspace);
  const uid = useId();
  const discoveryLiveId = `${uid}-discovery-live`;
  const previousDiscoveryAnnouncementRef = useRef('');
  const isWorkspacePanelActive = workspacePanel?.isActive;
  const conversationProfile = useChatConversationInfo(workspacePanel?.tab.conversationId)?.profileSlug;
  const accessibilityOrigin = useMemo(() => (
    workspacePanel ? buildVoiceAccessibilityOriginFromTab(workspacePanel.tab, workspace, conversationProfile) : undefined
  ), [workspace, workspacePanel, conversationProfile]);

  const resourceSuffix = discoveryResourceName ? ` (${discoveryResourceName})` : '';

  const [keepOAuthFields, setKeepOAuthFields] = useState(false);
  const keepOAuthFieldsOpen = () => setKeepOAuthFields(true);
  const automaticClientAvailable = oauthManaged && (
    !!discoveryRegistrationUrl || (discoveryCIMDOnly && authType === 'oauth2_pkce')
  );
  const hasAutomaticClient = discoveryStatus === 'found' && automaticClientAvailable;
  const discoveredWithoutAutomaticClient = discoveryStatus === 'found' && !automaticClientAvailable;
  const isManualMode =
    discoveryStatus === 'not_found' || discoveryStatus === 'partial' || discoveryStatus === 'manual';
  const showOAuthFields = isManualMode || discoveredWithoutAutomaticClient ||
    (hasAutomaticClient && discoveryCIMDOnly && keepOAuthFields);

  const discoveryLiveText = (() => {
    switch (discoveryStatus) {
      case 'loading':
        return t('mcp.connection.checkingOAuth');
      case 'found':
        return hasAutomaticClient
          ? t('mcp.connection.oauthAutomaticClient', {
              resourceName: resourceSuffix,
            })
          : t('mcp.connection.oauthDetectedNoDCR', {
              resourceName: resourceSuffix,
            });
      case 'not_found':
        return t('mcp.connection.oauthNotDetected');
      case 'partial':
        return t('mcp.connection.oauthPartiallyDetected', {
          resourceName: resourceSuffix,
        });
      default:
        return '';
    }
  })();

  useEffect(() => {
    if (!discoveryLiveText) {
      previousDiscoveryAnnouncementRef.current = '';
      return;
    }
    if (discoveryLiveText === previousDiscoveryAnnouncementRef.current) return;

    const didAnnounce = announceRequest({
      message: discoveryLiveText,
      origin: accessibilityOrigin,
      eventType: 'progress',
    });
    if (didAnnounce) {
      previousDiscoveryAnnouncementRef.current = discoveryLiveText;
    }
  }, [accessibilityOrigin, announceRequest, discoveryLiveText, isWorkspacePanelActive]);

  return (
    <section className="mcp-section" aria-labelledby="mcp-section-connection">
      <h3 id="mcp-section-connection">{t('mcp.connection.title')}</h3>
      <div className="mcp-fields">
        {/* === stdio === */}
        {(transport === 'stdio' || transport === 'plugin-stdio') && (
          <>
            <Input
              label={t('mcp.connection.command')}
              type="text"
              readOnly={transport === 'plugin-stdio'}
              value={command}
              onChange={(e) => onCommandChange(e.target.value)}
              placeholder={t('mcp.connection.commandPlaceholder')}
              required
              fullWidth
            />
            <Input
              label={t('mcp.connection.args')}
              type="text"
              readOnly={transport === 'plugin-stdio'}
              value={args}
              onChange={(e) => onArgsChange(e.target.value)}
              placeholder={t('mcp.connection.argsPlaceholder')}
              hint={t('mcp.connection.argsSeparated')}
              fullWidth
            />
            <Textarea
              label={t('mcp.connection.envVars')}
              rows={4}
              readOnly={transport === 'plugin-stdio'}
              value={envText}
              onChange={(e) => onEnvTextChange(e.target.value)}
              placeholder={t('mcp.connection.envExample')}
              hint={t('mcp.connection.envVarsHint')}
              fullWidth
            />
          </>
        )}

        {/* === HTTP (remoto) === */}
        {isHTTPTransport(transport) && (
          <>
            <Input
              label={t('mcp.connection.serverUrl')}
              type="url"
              value={url}
              onChange={(e) => onUrlChange(e.target.value)}
              onBlur={onUrlBlur}
              placeholder={t('mcp.connection.serverUrlPlaceholder')}
              required
              fullWidth
            />

            <div
              id={discoveryLiveId}
              className="mcp-discovery-live"
            >
              {discoveryLiveText}
            </div>

            {hasAutomaticClient && !showOAuthFields && (
              <p className="mcp-hint mcp-hint--success">
                {t('mcp.connection.browserAuthHint')}{' '}
                <button type="button" className="mcp-link-btn" onClick={onManualOverride}>
                  {t('mcp.connection.configureManually')}
                </button>
              </p>
            )}

            {showOAuthFields && (
              <fieldset className="mcp-fieldset" onFocusCapture={keepOAuthFieldsOpen}>
                <legend className="mcp-fieldset__legend">{t('mcp.connection.auth')}</legend>

                <Select
                  label={t('mcp.connection.authType')}
                  value={authType}
                  onChange={(e) => onAuthTypeChange(e.target.value)}
                  fullWidth
                  options={[
                    { value: 'none', label: t('mcp.connection.authNone') },
                    { value: 'bearer', label: t('mcp.connection.authBearer') },
                    { value: 'basic', label: t('mcp.connection.authBasic') },
                    {
                      value: 'oauth2_client_credentials',
                      label: t('mcp.connection.authClientCredentials'),
                    },
                    { value: 'oauth2_pkce', label: t('mcp.connection.authPKCE') },
                  ]}
                />

                {hasExistingAuth && authType !== 'none' && authType !== 'oauth2_client_credentials' && authType !== 'oauth2_pkce' && (
                  <p className="mcp-hint mcp-hint--success">
                    {t('mcp.connection.credentialConfigured')}
                  </p>
                )}

                {(authType === 'bearer' || authType === 'basic') && credentialEditor}

                <OAuthClientFields
                  authType={authType}
                  hasExistingAuth={hasExistingAuth}
                  oauth2ClientId={oauth2ClientId}
                  oauth2ClientSecret={oauth2ClientSecret}
                  oauth2TokenUrl={oauth2TokenUrl}
                  oauth2AuthUrl={oauth2AuthUrl}
                  oauth2Scopes={oauth2Scopes}
                  onOAuth2ClientIdChange={onOAuth2ClientIdChange}
                  onOAuth2ClientSecretChange={onOAuth2ClientSecretChange}
                  onOAuth2TokenUrlChange={onOAuth2TokenUrlChange}
                  onOAuth2AuthUrlChange={onOAuth2AuthUrlChange}
                  onOAuth2ScopesChange={onOAuth2ScopesChange}
                />

                {discoveredWithoutAutomaticClient && (authType === 'oauth2_pkce' || authType === 'oauth2_client_credentials') && (
                  !oauthManaged ? (
                    <p className="mcp-hint" role="note">{t('mcp.error.migrationRequired')}</p>
                  ) : authType === 'oauth2_pkce' ? (
                    <p className="mcp-hint">{t('mcp.connection.browserAuthHintBrief')}</p>
                  ) : null
                )}

                {authType !== 'none' && (
                  <p className="mcp-hint" role="note">
                    {t('mcp.connection.encryptedStorage')}
                  </p>
                )}
              </fieldset>
            )}
          </>
        )}

        {/* === Avançado === */}
        <details className="mcp-advanced">
          <summary>{t('mcp.connection.advanced')}</summary>
          <div className="mcp-fields">
            {isHTTPTransport(transport) && showOAuthFields && authType === 'oauth2_pkce' && (
              <OAuthCallbackFields oauth2CallbackHost={oauth2CallbackHost} oauth2CallbackPort={oauth2CallbackPort} onOAuth2CallbackHostChange={onOAuth2CallbackHostChange} onOAuth2CallbackPortChange={onOAuth2CallbackPortChange} onFocus={keepOAuthFieldsOpen} />
            )}
            {oauthManaged && isHTTPTransport(transport) && (authType === 'oauth2_client_credentials' || (authType === 'oauth2_pkce' && (showOAuthFields || !hasAutomaticClient) && !oauthDCRRegistered)) && (
              <OAuthTokenAuthField authType={authType} value={oauth2TokenAuthMethod} onChange={onOAuth2TokenAuthMethodChange} onFocus={keepOAuthFieldsOpen} />
            )}
            <fieldset className="mcp-fieldset">
              <legend className="mcp-fieldset__legend">{t('mcp.connection.options')}</legend>
              <div className="mcp-options">
                <Checkbox
                  label={t('mcp.connection.enabled')}
                  checked={enabled}
                  onChange={(e) => onEnabledChange(e.target.checked)}
                />
                <Checkbox
                  label={t('mcp.connection.autoConnect')}
                  checked={autoConnect}
                  onChange={(e) => onAutoConnectChange(e.target.checked)}
                />
                {isHTTPTransport(transport) && (
                  <Checkbox
                    label={t('mcp.connection.preferBridge')}
                    checked={preferBridge}
                    onChange={(e) => onPreferBridgeChange(e.target.checked)}
                  />
                )}
              </div>
            </fieldset>
          </div>
        </details>
      </div>
    </section>
  );
}
