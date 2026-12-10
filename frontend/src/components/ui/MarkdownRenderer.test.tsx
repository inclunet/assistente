import { StrictMode } from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen, fireEvent, within, waitFor } from '@testing-library/react';
import { MarkdownRenderer } from './MarkdownRenderer';

const mermaidMocks = vi.hoisted(() => ({
  initialize: vi.fn(),
  render: vi.fn(),
}));

const accessibleMermaidMocks = vi.hoisted(() => ({
  loadMermaid: vi.fn(),
  renderAccessibleMermaid: vi.fn(),
}));

const { navigate, browserOpen } = vi.hoisted(() => ({ navigate: vi.fn(), browserOpen: vi.fn() }));
vi.mock('@wailsjs/runtime/runtime', async (original) => ({ ...await original<typeof import('@wailsjs/runtime/runtime')>(), BrowserOpenURL: browserOpen }));
vi.mock('react-router-dom', () => ({
  useNavigate: () => navigate,
}));

vi.mock('../../hooks/useAnchoredContextMenu', () => ({
  useAnchoredContextMenu: () => ({
    menu: { items: [], x: 0, y: 0, visible: false, ariaLabel: '' },
    openAtPoint: vi.fn(),
    closeMenu: vi.fn(),
    onSelectItem: vi.fn(),
  }),
}));

vi.mock('mermaid', () => ({
  default: mermaidMocks,
}));

vi.mock('../../lib/accessibleMermaid', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../lib/accessibleMermaid')>();
  return {
    ...actual,
    loadMermaid: accessibleMermaidMocks.loadMermaid,
    renderAccessibleMermaid: accessibleMermaidMocks.renderAccessibleMermaid,
  };
});

describe('MarkdownRenderer', () => {
  beforeEach(() => {
    mermaidMocks.initialize.mockClear();
    mermaidMocks.render.mockReset();
    mermaidMocks.render.mockResolvedValue({ svg: '<svg aria-label="Diagrama"></svg>' });
    accessibleMermaidMocks.loadMermaid.mockReset();
    accessibleMermaidMocks.loadMermaid.mockResolvedValue(mermaidMocks);
    accessibleMermaidMocks.renderAccessibleMermaid.mockReset();
    accessibleMermaidMocks.renderAccessibleMermaid.mockImplementation(
      async ({ container, navigationEnabled, ariaLabel }: {
        container: HTMLElement;
        navigationEnabled: boolean;
        ariaLabel: string;
      }) => {
        container.setAttribute('role', 'group');
        container.setAttribute('aria-label', ariaLabel);
        container.tabIndex = navigationEnabled ? 0 : -1;
        const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
        container.appendChild(svg);
        return {
          svg,
          graph: { nodes: [], edges: [], direction: 'LR', diagramType: 'flowchart-v2' },
          diagramType: 'flowchart-v2',
          navigable: navigationEnabled,
          cleanup: vi.fn(),
        };
      },
    );
  });

  it('abre o link web no navegador do sistema e cancela a navegação do WebView', () => {
    render(<MarkdownRenderer content="[Link](http://example.com)" />);

    const link = screen.getByRole('link', { name: 'Link' });
    expect(link).not.toHaveAttribute('target');
    expect(fireEvent.click(link)).toBe(false);
    expect(browserOpen).toHaveBeenCalledWith('http://example.com');
    expect(link).toHaveAttribute('rel', 'noopener noreferrer');
    expect(link).toHaveAttribute('tabindex', '-1');
  });

  it('ativa o deeplink pelo teclado sem enviá-lo ao navegador', () => {
    render(<MarkdownRenderer content="[Histórico](assistente://navigate/history)" tabNavigation="enabled" />);
    const link = screen.getByRole('link');
    browserOpen.mockClear();
    fireEvent.keyDown(link, { key: 'Enter' });
    expect(navigate).toHaveBeenCalledWith('/history');
    expect(browserOpen).not.toHaveBeenCalled();
  });

  it('abre HTTP(S) com o botão do meio e bloqueia ações internas nesse gesto', () => {
    navigate.mockClear();
    browserOpen.mockClear();
    render(<MarkdownRenderer content="[Web](https://example.org) [Histórico](assistente://navigate/history)" />);
    for (const link of screen.getAllByRole('link')) {
      expect(fireEvent(link, new MouseEvent('auxclick', { bubbles: true, cancelable: true, button: 1 }))).toBe(false);
    }
    expect(browserOpen.mock.calls).toEqual([['https://example.org']]);
    expect(navigate).not.toHaveBeenCalled();
  });

  it('habilita links na ordem de Tab somente quando a região está em leitura', () => {
    const { rerender } = render(
      <MarkdownRenderer content="[Link](http://example.com)" tabNavigation="disabled" />,
    );
    expect(screen.getByRole('link', { name: 'Link' })).toHaveAttribute('tabindex', '-1');

    rerender(
      <MarkdownRenderer content="[Link](http://example.com)" tabNavigation="enabled" />,
    );
    expect(screen.getByRole('link', { name: 'Link' })).toHaveAttribute('tabindex', '0');
  });

  it('preserva o foco no mesmo link quando o conteúdo é atualizado', () => {
    const focus = vi.spyOn(HTMLAnchorElement.prototype, 'focus');
    const { rerender } = render(<MarkdownRenderer content="[Link](https://example.com)" tabNavigation="enabled" />);
    screen.getByRole('link', { name: 'Link' }).focus();
    rerender(<MarkdownRenderer content="[Link](https://example.com) texto adicional" tabNavigation="enabled" />);
    expect(screen.getByRole('link', { name: 'Link' })).toHaveFocus();
    expect(focus).toHaveBeenLastCalledWith({ preventScroll: true });
    focus.mockRestore();
  });

  it('preserva o link focado ao reconstruir uma tabela durante o streaming', () => {
    const focus = vi.spyOn(HTMLAnchorElement.prototype, 'focus');
    const table = '| Coluna |\n| --- |\n| [Link](https://example.com) |';
    const { rerender } = render(<MarkdownRenderer content={table} tabNavigation="enabled" />);
    screen.getByRole('link', { name: 'Link' }).focus();
    rerender(<MarkdownRenderer content={`${table}\n\nNovo texto`} tabNavigation="enabled" />);
    expect(screen.getByRole('link', { name: 'Link' })).toHaveFocus();
    expect(focus).toHaveBeenLastCalledWith({ preventScroll: true });
    focus.mockRestore();
  });

  it('não desvia o foco de um controle externo durante a atualização', () => {
    const { rerender } = render(<><input aria-label="Outro campo" /><MarkdownRenderer content="[Link](https://example.com)" tabNavigation="enabled" /></>);
    const input = screen.getByRole('textbox', { name: 'Outro campo' });
    input.focus();
    rerender(<><input aria-label="Outro campo" /><MarkdownRenderer content="[Link](https://example.com) texto adicional" tabNavigation="enabled" /></>);
    expect(input).toHaveFocus();
  });

  it('identifica o link pelo texto quando o destino é compartilhado', () => {
    const { rerender } = render(<MarkdownRenderer content={'[Primeiro](https://example.com) [Segundo](https://example.com)'} tabNavigation="enabled" />);
    screen.getByRole('link', { name: 'Primeiro' }).focus();
    rerender(<MarkdownRenderer content={'[Primeiro](https://example.com) [Segundo](https://example.com) novo'} tabNavigation="enabled" />);
    expect(screen.getByRole('link', { name: 'Primeiro' })).toHaveFocus();
  });

  it('torna imagens interativas sem criar tab stop fora da região de leitura', () => {
    render(<MarkdownRenderer content={'![Gato](http://example.com/cat.png)'} />);

    const img = screen.getByAltText('Gato');
    expect(img).toHaveAttribute('role', 'button');
    expect(img).toHaveAttribute('tabindex', '-1');
    expect(img).toHaveClass('markdown-image--interactive');
  });

  it('habilita imagens interativas na ordem de Tab durante a leitura', () => {
    render(
      <MarkdownRenderer
        content={'![Gato](http://example.com/cat.png)'}
        tabNavigation="enabled"
      />,
    );

    expect(screen.getByAltText('Gato')).toHaveAttribute('tabindex', '0');
  });

  it('abre o visualizador de imagem ao clicar', () => {
    render(<MarkdownRenderer content={'![Gato](http://example.com/cat.png)'} />);

    expect(screen.queryByRole('dialog')).toBeNull();

    fireEvent.click(screen.getByAltText('Gato'));

    expect(screen.getByRole('dialog')).toBeInTheDocument();
  });

  it('abre o visualizador com Enter no teclado', () => {
    render(<MarkdownRenderer content={'![Gato](http://example.com/cat.png)'} />);

    fireEvent.keyDown(screen.getByAltText('Gato'), { key: 'Enter' });

    expect(screen.getByRole('dialog')).toBeInTheDocument();
  });

  it('preserva link nativo como única parada de Tab quando ele envolve imagem', () => {
    const { container } = render(
      <MarkdownRenderer
        content={'[![Gato](http://example.com/cat.png)](http://example.com/page)'}
        tabNavigation="enabled"
      />,
    );

    const link = container.querySelector('a[href]');
    const image = screen.getByAltText('Gato');
    expect(link).not.toBeNull();
    expect(link).not.toHaveAttribute('role');
    expect(link).toHaveAttribute('tabindex', '0');
    expect(link).toHaveAccessibleName('Gato');
    expect(image).not.toHaveAttribute('role');
    expect(image).not.toHaveAttribute('tabindex');
    expect(container.querySelectorAll('[tabindex="0"]')).toHaveLength(1);

    let clickWasPreventedByRenderer = true;
    link!.addEventListener('click', (event) => {
      clickWasPreventedByRenderer = event.defaultPrevented;
      event.preventDefault();
    }, { once: true });
    fireEvent.click(image);
    expect(clickWasPreventedByRenderer).toBe(false);
    expect(fireEvent.keyDown(link!, { key: 'Enter' })).toBe(true);
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('ignora imagens sem src e não as torna interativas', () => {
    render(<MarkdownRenderer content={'![vazia]() ![Gato](http://example.com/cat.png)'} />);

    const empty = screen.getByAltText('vazia');
    expect(empty).not.toHaveAttribute('role', 'button');
    expect(empty).not.toHaveClass('markdown-image--interactive');

    const valid = screen.getByAltText('Gato');
    expect(valid).toHaveAttribute('role', 'button');
  });

  it('clicar numa imagem válida abre a correta mesmo com imagem inválida antes', () => {
    render(<MarkdownRenderer content={'![vazia]() ![Gato](http://example.com/cat.png)'} />);

    fireEvent.click(screen.getByAltText('Gato'));

    const dialog = screen.getByRole('dialog');
    expect(within(dialog).getByAltText('Gato')).toBeInTheDocument();
    expect(within(dialog).queryByAltText('vazia')).toBeNull();
  });

  it('a navegação do viewer percorre apenas imagens válidas', () => {
    render(
      <MarkdownRenderer
        content={'![vazia]() [![Pássaro](http://example.com/bird.png)](http://example.com/page) ![Gato](http://example.com/cat.png) ![Cachorro](http://example.com/dog.png)'}
      />,
    );

    fireEvent.click(screen.getByAltText('Gato'));
    const dialog = screen.getByRole('dialog');
    expect(within(dialog).getByAltText('Gato')).toBeInTheDocument();

    // Só há 2 imagens independentes: voltar a partir da primeira leva à última
    // (Cachorro), nunca à imagem vazia nem à imagem que representa um link.
    fireEvent.keyDown(document, { key: 'ArrowLeft' });
    expect(within(dialog).getByAltText('Cachorro')).toBeInTheDocument();
    expect(within(dialog).queryByAltText('vazia')).toBeNull();
    expect(within(dialog).queryByAltText('Pássaro')).toBeNull();

    fireEvent.keyDown(document, { key: 'ArrowRight' });
    expect(within(dialog).getByAltText('Gato')).toBeInTheDocument();
  });

  it('não renderiza o mesmo bloco Mermaid duas vezes durante renderização assíncrona', async () => {
    render(
      <StrictMode>
        <MarkdownRenderer content={'```mermaid\ngraph TD\nA-->B\n```'} />
      </StrictMode>,
    );

    await waitFor(() => {
      expect(screen.getAllByRole('group', { name: 'Mermaid diagram' })).toHaveLength(1);
    });
  });

  it('habilita a navegação do diagrama somente durante a leitura', async () => {
    const content = '```mermaid\nflowchart LR\nA-->B\n```';
    const { rerender } = render(
      <MarkdownRenderer content={content} tabNavigation="disabled" />,
    );

    expect(await screen.findByRole('group', { name: 'Mermaid diagram' }))
      .toHaveAttribute('tabindex', '-1');
    expect(accessibleMermaidMocks.renderAccessibleMermaid)
      .toHaveBeenLastCalledWith(expect.objectContaining({ navigationEnabled: false }));

    rerender(<MarkdownRenderer content={content} tabNavigation="enabled" />);

    await waitFor(() => {
      expect(screen.getByRole('group', { name: 'Mermaid diagram' }))
        .toHaveAttribute('tabindex', '0');
    });
    expect(accessibleMermaidMocks.renderAccessibleMermaid)
      .toHaveBeenLastCalledWith(expect.objectContaining({ navigationEnabled: true }));
  });

  it('mostra erro Mermaid compacto sem despejar stack no preview', async () => {
    accessibleMermaidMocks.renderAccessibleMermaid.mockRejectedValue(
      new Error('Syntax error in text\nmermaid version 11.14.0'),
    );

    render(<MarkdownRenderer content={'```mermaid\ntexto inválido\n```'} />);

    expect(await screen.findByText('Error rendering Mermaid')).toBeInTheDocument();
    expect(screen.getByText(/rest of the content remains available/)).toBeInTheDocument();
    const details = screen.getByText('Show technical details').closest('details');
    expect(details).not.toHaveAttribute('open');
    expect(screen.getByText('Show technical details')).toHaveAttribute('tabindex', '-1');
    const error = within(details as HTMLElement).getByText(/Syntax error in text/);
    expect(error).toHaveTextContent('mermaid version 11.14.0');
    expect(error.textContent).not.toMatch(/\bat\s+/);
  });

  it('habilita os detalhes do erro na ordem de Tab somente durante a leitura', async () => {
    accessibleMermaidMocks.renderAccessibleMermaid.mockRejectedValue(
      new Error('Syntax error in text'),
    );

    render(
      <MarkdownRenderer
        content={'```mermaid\ntexto inválido\n```'}
        tabNavigation="enabled"
      />,
    );

    expect(await screen.findByText('Show technical details')).toHaveAttribute('tabindex', '0');
  });

  it('isola um Mermaid inválido e continua renderizando o conteúdo e os demais diagramas', async () => {
    accessibleMermaidMocks.renderAccessibleMermaid
      .mockRejectedValueOnce(new Error('Syntax error in text\nmermaid version 11.14.0'))
      .mockImplementationOnce(async ({ container, ariaLabel }: {
        container: HTMLElement;
        ariaLabel: string;
      }) => {
        container.setAttribute('role', 'group');
        container.setAttribute('aria-label', ariaLabel);
        container.tabIndex = -1;
        const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
        container.appendChild(svg);
        return {
          svg,
          graph: { nodes: [], edges: [], direction: 'LR', diagramType: 'flowchart-v2' },
          diagramType: 'flowchart-v2',
          navigable: false,
          cleanup: vi.fn(),
        };
      });

    render(
      <MarkdownRenderer
        content={'Antes\n\n```mermaid\ninválido\n```\n\nEntre\n\n```mermaid\nflowchart LR\nA-->B\n```\n\nDepois'}
      />,
    );

    expect(await screen.findByText('Error rendering Mermaid')).toBeInTheDocument();
    await waitFor(() => {
      expect(accessibleMermaidMocks.renderAccessibleMermaid).toHaveBeenCalledTimes(2);
    });
    expect(screen.getByText('Antes')).toBeInTheDocument();
    expect(screen.getByText('Entre')).toBeInTheDocument();
    expect(screen.getByText('Depois')).toBeInTheDocument();
    expect(screen.getByRole('group', { name: 'Mermaid diagram' })).toBeInTheDocument();
  });
});
