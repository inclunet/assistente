import { afterEach, describe, it, expect, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { McpConnectionSection } from './McpConnectionSection';
import type { ComponentProps } from 'react';
import ptBR from '../../locales/pt-BR';
import { WorkspacePanelProvider } from '../workspace/WorkspacePanelContext';
import type { WorkspaceTab } from '../../store/workspaceStore';

const announceRequestMock = vi.hoisted(() => vi.fn(() => true));

function resolveLocaleString(key: string, vars?: Record<string, unknown>): string | undefined {
  const root = (ptBR as { translation: Record<string, unknown> }).translation;
  const value = key.split('.').reduce<unknown>((acc, part) => {
    if (!acc || typeof acc !== 'object') return undefined;
    return (acc as Record<string, unknown>)[part];
  }, root);

  if (typeof value !== 'string') return undefined;

  if (!vars) return value;
  return value.replace(/\{\{\s*(\w+)\s*\}\}/g, (_match, varName: string) => {
    const v = vars[varName];
    return v == null ? '' : String(v);
  });
}

vi.mock('react-i18next', async (importOriginal) => {
  const actual = await importOriginal<typeof import('react-i18next')>();
  return {
    ...actual,
    useTranslation: () => ({
      t: (key: string, options?: string | Record<string, unknown>) => {
        const vars = options && typeof options === 'object' ? (options as Record<string, unknown>) : undefined;
        return resolveLocaleString(key, vars) ?? key;
      },
    }),
  };
});

vi.mock('../../hooks/useAnnouncer', () => ({
  useAnnouncer: () => ({
    announceRequest: announceRequestMock,
  }),
}));

const noop = () => {};

const baseProps: ComponentProps<typeof McpConnectionSection> = {
  transport: 'streamable',
  command: '',
  args: '',
  url: 'https://example.com/mcp',
  envText: '',
  enabled: true,
  autoConnect: true,
  preferBridge: false,
  authType: 'oauth2_pkce',
  hasExistingAuth: false,
  oauth2ClientId: 'my-client',
  oauth2ClientSecret: '',
  oauth2TokenUrl: 'https://auth.example.com/token',
  oauth2AuthUrl: 'https://auth.example.com/authorize',
  oauth2Scopes: 'openid',
  oauth2CallbackPort: '',
  oauth2CallbackHost: '',
  discoveryStatus: 'not_found',
  discoveryResourceName: '',
  discoveryRegistrationUrl: '',
  onCommandChange: noop,
  onArgsChange: noop,
  onUrlChange: noop,
  onEnvTextChange: noop,
  onEnabledChange: noop,
  onAutoConnectChange: noop,
  onPreferBridgeChange: noop,
  onAuthTypeChange: noop,
  onOAuth2ClientIdChange: noop,
  onOAuth2ClientSecretChange: noop,
  onOAuth2TokenUrlChange: noop,
  onOAuth2AuthUrlChange: noop,
  onOAuth2ScopesChange: noop,
  onOAuth2CallbackPortChange: noop,
  onOAuth2CallbackHostChange: noop,
  onUrlBlur: noop,
  onManualOverride: noop,
};

function renderWith(overrides: Partial<ComponentProps<typeof McpConnectionSection>> = {}) {
  return render(<McpConnectionSection {...baseProps} {...overrides} />);
}

function renderWithPanel(overrides: Partial<ComponentProps<typeof McpConnectionSection>> = {}) {
  return renderWithPanelState(false, overrides);
}

function renderWithPanelState(
  isActive: boolean,
  overrides: Partial<ComponentProps<typeof McpConnectionSection>> = {}
) {
  const tab: WorkspaceTab = {
    id: 'tab-mcp',
    type: 'editor',
    title: 'MCP',
    position: 0,
  };

  return render(
    <WorkspacePanelProvider value={{ tab, isActive }}>
      <McpConnectionSection {...baseProps} {...overrides} />
    </WorkspacePanelProvider>
  );
}

describe('McpConnectionSection — Discovery states', () => {
  afterEach(() => {
    announceRequestMock.mockClear();
    announceRequestMock.mockReturnValue(true);
  });

  it.each([
    { discoveryRegistrationUrl: 'https://auth.example.com/register' },
    { discoveryRegistrationUrl: '', discoveryCIMDOnly: true },
  ])('seleciona cliente automaticamente quando a descoberta permite (caso %#)', (discovery) => {
    renderWith({
      discoveryStatus: 'found',
      oauthManaged: true,
      ...discovery,
    });
    expect(screen.queryByLabelText('Client ID')).not.toBeInTheDocument();
    expect(screen.getByText(/identificador do cliente será selecionado automaticamente/)).toBeInTheDocument();
  });

  it('orienta a migração do cadastro legado mesmo quando o emissor oferece CIMD', () => {
    renderWith({ discoveryStatus: 'found', discoveryCIMDOnly: true });
    expect(screen.getByText(resolveLocaleString('mcp.error.migrationRequired')!)).toBeInTheDocument();
    expect(screen.getByLabelText(/Client ID/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Configurar manualmente' })).not.toBeInTheDocument();
  });

  it.each(['Token URL', 'Porta do callback'])('mantém o foco em %s quando o cadastro passa a aceitar CIMD', async (label) => {
    const props = { ...baseProps, discoveryStatus: 'found' as const, oauthManaged: true, oauth2CallbackPort: '8888' };
    const { rerender } = render(<McpConnectionSection {...props} />);
    if (label === 'Porta do callback') {
      await userEvent.click(screen.getByText('Avançado'));
    }
    const input = screen.getByLabelText(new RegExp(label));
    await userEvent.click(input);
    expect(input).toHaveFocus();

    rerender(<McpConnectionSection {...props} discoveryCIMDOnly oauth2CallbackPort="" />);
    expect(screen.getByLabelText(new RegExp(label))).toBe(input);
    expect(input).toHaveFocus();
    expect(screen.getByText(/identificador do cliente será selecionado automaticamente/)).toBeInTheDocument();
  });

  it('sem DCR: exibe dados autocompletados e o fluxo efetivo sem abrir modo manual', () => {
    renderWith({
      discoveryStatus: 'found',
      discoveryRegistrationUrl: '',
    });
    expect(screen.getByLabelText(/Client ID/)).toBeInTheDocument();
    expect(screen.getByLabelText(/Client Secret/)).toBeInTheDocument();
    expect(screen.getByLabelText('Tipo de autenticação')).toHaveValue('oauth2_pkce');
    expect(screen.getByLabelText(/Authorization URL/)).toHaveValue(baseProps.oauth2AuthUrl);
    expect(screen.getByLabelText(/Token URL/)).toHaveValue(baseProps.oauth2TokenUrl);
    expect(screen.getByLabelText(/Scopes/)).toHaveValue(baseProps.oauth2Scopes);
  });

  it('sem DCR: permite corrigir Client Credentials e não promete login no navegador nesse fluxo', async () => {
    const change = vi.fn();
    renderWith({ discoveryStatus: 'found', authType: 'oauth2_client_credentials', onAuthTypeChange: change });
    expect(screen.getByLabelText('Tipo de autenticação')).toHaveValue('oauth2_client_credentials');
    expect(screen.queryByText(/browser abrirá/)).not.toBeInTheDocument();
    expect(screen.queryByLabelText(/Callback Host/)).not.toBeInTheDocument();
    await userEvent.selectOptions(screen.getByLabelText('Tipo de autenticação'), 'oauth2_pkce');
    expect(change).toHaveBeenCalledWith('oauth2_pkce');
  });

  it.each(['oauth2_pkce', 'oauth2_client_credentials'] as const)('sem DCR: orienta migração de cadastro legado %s', (authType) => {
    renderWith({ discoveryStatus: 'found', authType, oauthManaged: false });
    expect(screen.getByText(/Abra Diagnóstico OAuth, crie um snapshot/)).toBeInTheDocument();
    expect(screen.queryByText(/browser abrirá/)).not.toBeInTheDocument();
  });

  it('sem DCR: orienta navegador somente para PKCE gerenciado', () => {
    renderWith({ discoveryStatus: 'found', authType: 'oauth2_pkce', oauthManaged: true });
    expect(screen.getByText(/browser abrirá/)).toBeInTheDocument();
    expect(screen.queryByText(/Abra Diagnóstico OAuth, crie um snapshot/)).not.toBeInTheDocument();
  });

  it('discovery falhou: exibe configuração manual completa', () => {
    renderWith({ discoveryStatus: 'not_found' });
    expect(screen.getByLabelText('Tipo de autenticação')).toBeInTheDocument();
  });

  it('discovery parcial: informa a limitação e mantém configuração manual disponível', () => {
    renderWith({
      discoveryStatus: 'partial',
      discoveryResourceName: 'Recurso profundo',
    });

    expect(screen.getByText(/Metadados do recurso detectados \(Recurso profundo\)/)).toBeInTheDocument();
    expect(screen.getByLabelText('Tipo de autenticação')).toBeInTheDocument();
  });

  it('modo manual: exibe configuração completa sem anunciar falha', () => {
    renderWith({ discoveryStatus: 'manual' });

    expect(screen.getByLabelText('Tipo de autenticação')).toBeInTheDocument();
    expect(screen.queryByText('Metadados OAuth não detectados. Configure manualmente.')).not.toBeInTheDocument();
    expect(announceRequestMock).not.toHaveBeenCalled();
  });

  it('idle: não exibe campos OAuth', () => {
    renderWith({ discoveryStatus: 'idle' });
    expect(screen.queryByLabelText('Client ID')).not.toBeInTheDocument();
    expect(screen.queryByLabelText('Tipo de autenticação')).not.toBeInTheDocument();
  });

  it('loading: mostra mensagem de verificação', () => {
    renderWith({ discoveryStatus: 'loading' });
    expect(screen.getByText(/Verificando configuração OAuth/)).toBeInTheDocument();
  });

  it('anuncia mudanças de discovery pelo broker global', () => {
    const { rerender } = renderWith({ discoveryStatus: 'idle' });

    expect(announceRequestMock).not.toHaveBeenCalled();

    rerender(<McpConnectionSection {...baseProps} discoveryStatus="loading" />);
    expect(announceRequestMock).toHaveBeenCalledWith({
      message: 'Verificando configuração OAuth do servidor…',
      origin: undefined,
      eventType: 'progress',
    });

    rerender(<McpConnectionSection {...baseProps} discoveryStatus="not_found" />);
    expect(announceRequestMock).toHaveBeenCalledWith({
      message: 'Metadados OAuth não detectados. Configure manualmente.',
      origin: undefined,
      eventType: 'progress',
    });
  });

  it('inclui origem do painel nos anúncios de discovery', () => {
    renderWithPanel({ discoveryStatus: 'loading' });

    expect(announceRequestMock).toHaveBeenCalledWith({
      message: 'Verificando configuração OAuth do servidor…',
      origin: {
        tabId: 'tab-mcp',
        surfaceId: 'tab-mcp',
        conversationId: undefined,
        surfaceType: 'editor',
        profileSlug: null,
        title: 'MCP',
      },
      eventType: 'progress',
    });
  });

  it('reanuncia loading quando discovery volta para idle entre tentativas', () => {
    const { rerender } = renderWith({ discoveryStatus: 'loading' });

    expect(announceRequestMock).toHaveBeenCalledWith({
      message: 'Verificando configuração OAuth do servidor…',
      origin: undefined,
      eventType: 'progress',
    });
    announceRequestMock.mockClear();

    rerender(<McpConnectionSection {...baseProps} discoveryStatus="idle" />);
    rerender(<McpConnectionSection {...baseProps} discoveryStatus="loading" />);

    expect(announceRequestMock).toHaveBeenCalledWith({
      message: 'Verificando configuração OAuth do servidor…',
      origin: undefined,
      eventType: 'progress',
    });
  });

  it('não deduplica discovery quando broker rejeita anúncio em painel inativo', () => {
    announceRequestMock.mockReturnValueOnce(false).mockReturnValue(true);
    const { rerender } = renderWithPanelState(false, { discoveryStatus: 'loading' });

    expect(announceRequestMock).toHaveBeenCalledTimes(1);
    expect(announceRequestMock).toHaveBeenLastCalledWith({
      message: 'Verificando configuração OAuth do servidor…',
      origin: {
        tabId: 'tab-mcp',
        surfaceId: 'tab-mcp',
        conversationId: undefined,
        surfaceType: 'editor',
        profileSlug: null,
        title: 'MCP',
      },
      eventType: 'progress',
    });

    rerender(
      <WorkspacePanelProvider
        value={{
          tab: {
            id: 'tab-mcp',
            type: 'editor',
            title: 'MCP',
            position: 0,
          },
          isActive: true,
        }}
      >
        <McpConnectionSection {...baseProps} discoveryStatus="loading" />
      </WorkspacePanelProvider>
    );

    expect(announceRequestMock).toHaveBeenCalledTimes(2);
    expect(announceRequestMock).toHaveBeenLastCalledWith({
      message: 'Verificando configuração OAuth do servidor…',
      origin: {
        tabId: 'tab-mcp',
        surfaceId: 'tab-mcp',
        conversationId: undefined,
        surfaceType: 'editor',
        profileSlug: null,
        title: 'MCP',
      },
      eventType: 'progress',
    });
  });
});

describe('McpConnectionSection — Callback Host (manual mode)', () => {
  it('exibe Select de Callback Host no avançado quando PKCE manual', () => {
    renderWith({ discoveryStatus: 'not_found', authType: 'oauth2_pkce' });
    expect(screen.getByLabelText('Callback Host')).toBeInTheDocument();
  });

  it('não exibe Callback Host para bearer', () => {
    renderWith({ discoveryStatus: 'not_found', authType: 'bearer' });
    expect(screen.queryByLabelText('Callback Host')).not.toBeInTheDocument();
  });

  it('tem as 3 opções de host corretas', () => {
    renderWith({ discoveryStatus: 'not_found', authType: 'oauth2_pkce' });
    const select = screen.getByLabelText('Callback Host');
    const options = within(select).getAllByRole('option');
    expect(options).toHaveLength(3);
    expect(options[0]).toHaveValue('localhost');
    expect(options[1]).toHaveValue('127.0.0.1');
    expect(options[2]).toHaveValue('[::1]');
  });

  it('valor padrão é localhost quando vazio', () => {
    renderWith({ discoveryStatus: 'not_found', oauth2CallbackHost: '' });
    expect(screen.getByLabelText('Callback Host')).toHaveValue('localhost');
  });

  it('seleciona 127.0.0.1', () => {
    renderWith({ discoveryStatus: 'not_found', oauth2CallbackHost: '127.0.0.1' });
    expect(screen.getByLabelText('Callback Host')).toHaveValue('127.0.0.1');
  });

  it('chama onOAuth2CallbackHostChange ao mudar', async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    renderWith({ discoveryStatus: 'not_found', onOAuth2CallbackHostChange: onChange });

    await user.selectOptions(screen.getByLabelText('Callback Host'), '127.0.0.1');
    expect(onChange).toHaveBeenCalledWith('127.0.0.1');
  });

  it('preview do redirect URI usa localhost como default', () => {
    renderWith({ discoveryStatus: 'not_found', oauth2CallbackPort: '3118', oauth2CallbackHost: '' });
    expect(screen.getByText(/http:\/\/localhost:3118\/callback/)).toBeInTheDocument();
  });

  it('preview do redirect URI reflete 127.0.0.1', () => {
    renderWith({ discoveryStatus: 'not_found', oauth2CallbackPort: '3118', oauth2CallbackHost: '127.0.0.1' });
    expect(screen.getByText(/http:\/\/127\.0\.0\.1:3118\/callback/)).toBeInTheDocument();
  });

  it('preview do redirect URI reflete [::1]', () => {
    renderWith({ discoveryStatus: 'not_found', oauth2CallbackPort: '8080', oauth2CallbackHost: '[::1]' });
    expect(screen.getByText(/http:\/\/\[::1\]:8080\/callback/)).toBeInTheDocument();
  });

  it('não exibe preview quando porta está vazia', () => {
    renderWith({ discoveryStatus: 'not_found', oauth2CallbackPort: '' });
    expect(screen.queryByText(/Redirect URI:/)).not.toBeInTheDocument();
  });
});

describe('McpConnectionSection — Callback Host (discovered, no DCR)', () => {
  it('exibe Callback Host no avançado quando discovery sem DCR', () => {
    renderWith({
      discoveryStatus: 'found',
      discoveryRegistrationUrl: '',
    });
    expect(screen.getByLabelText('Callback Host')).toBeInTheDocument();
  });
});

describe('McpConnectionSection — autenticação do cliente no OAuth compartilhado', () => {
  it('mostra e preserva o método público de um cliente PKCE manual', () => {
    renderWith({oauthManaged: true, oauth2TokenAuthMethod: 'none'});
    expect(screen.getByLabelText('Autenticação do cliente OAuth')).toHaveValue('none');
    expect(screen.getByRole('option', {name: 'Cliente público (sem segredo)'})).toBeInTheDocument();
  });
  it('permite escolher HTTP Basic pelo seletor rotulado', async () => {
    const onChange = vi.fn();
    renderWith({ oauthManaged: true, oauth2TokenAuthMethod: 'client_secret_post', onOAuth2TokenAuthMethodChange: onChange });
    await userEvent.selectOptions(screen.getByLabelText('Autenticação do cliente OAuth'), 'client_secret_basic');
    expect(onChange).toHaveBeenCalledWith('client_secret_basic');
  });
  it('preserva o formulário legado sem expor uma opção não aplicada', () => {
    renderWith({ oauthManaged: false });
    expect(screen.queryByLabelText('Autenticação do cliente OAuth')).not.toBeInTheDocument();
  });
});

it('oculta Basic/Post quando o discovery seleciona DCR público', () => {
 renderWith({oauthManaged:true, discoveryStatus:'found', discoveryRegistrationUrl:'https://issuer.example/register'});
 expect(screen.queryByLabelText('Autenticação do cliente OAuth')).not.toBeInTheDocument();
});

it.each(['manual', 'not_found'] as const)('mantém seletor oculto para DCR salvo no estado %s', (discoveryStatus) => {
 renderWith({oauthManaged:true, oauthDCRRegistered:true, discoveryStatus, discoveryRegistrationUrl:'https://issuer.example/register'});
 expect(screen.queryByLabelText('Autenticação do cliente OAuth')).not.toBeInTheDocument();
});

it('exibe os dados de execução do plugin em modo de leitura', () => {
  render(<McpConnectionSection {...baseProps} transport="plugin-stdio" command="node" args="dist/server.js" envText="MODE=offline" />);
  for (const value of ['node', 'dist/server.js', 'MODE=offline']) {
    expect(screen.getByDisplayValue(value)).toHaveAttribute('readonly');
  }
});
