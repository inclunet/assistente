import { describe, expect, it, vi } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { ReasoningSection } from './ReasoningSection';

vi.mock('react-i18next', async (importOriginal) => ({
  ...await importOriginal<typeof import('react-i18next')>(),
  useTranslation: () => ({ t: (key: string) => key, i18n: { language: "pt-BR" } }),
}));

describe('ReasoningSection', () => {
  it('nao renderiza sem reasoning', () => {
    render(<ReasoningSection reasoning="" />);
    expect(screen.queryByRole('button')).toBeNull();
  });

  it('dispara toggle ao clicar', () => {
    const onToggle = vi.fn();

    render(
      <ReasoningSection
        reasoning="texto"
        isExpanded={false}
        onToggle={onToggle}
      />
    );

    fireEvent.click(screen.getByRole('button'));
    expect(onToggle).toHaveBeenCalled();
  });

  it('torna o controle focável somente durante a leitura', () => {
    const { rerender } = render(
      <ReasoningSection reasoning="texto" isExpanded={false} />,
    );
    expect(screen.getByRole('button')).toHaveAttribute('tabindex', '-1');

    rerender(
      <ReasoningSection
        reasoning="texto"
        isExpanded={false}
        tabNavigationEnabled
      />,
    );
    expect(screen.getByRole('button')).toHaveAttribute('tabindex', '0');
  });
  it('mantém uma página estável com Unicode, foco e novos fragmentos', () => {
    const first = 'a'.repeat(8191) + '💡';
    const text = first + 'b'.repeat(8191) + 'fim';
    const view = (value: string, expanded: boolean) =>
      <ReasoningSection reasoning={value} isStreaming isExpanded={expanded} tabNavigationEnabled />;
    const { rerender } = render(view(text, false), { wrapper: MemoryRouter });
    expect(screen.queryByRole('region')).toBeNull();
    rerender(view(text, true));
    expect(screen.getByText(first)).toBeInTheDocument();
    const next = screen.getByRole('button', { name: 'chat.nextPage' });
    next.focus();
    fireEvent.click(next);
    expect(screen.getByText('b'.repeat(8191))).toBeInTheDocument();
    rerender(view(text + 'x'.repeat(512 * 1024), true));
    expect(next).toHaveFocus();
    expect(screen.getByText('b'.repeat(8191))).toBeInTheDocument();
    expect(screen.getByRole('region').textContent!.length).toBeLessThan(8500);
  });
  it('mantém a página acessível depois de substituir e voltar a ampliar o texto', () => {
    const view = (text: string) => <ReasoningSection reasoning={text} isStreaming isExpanded />;
    const { rerender } = render(view('a'.repeat(18000)));
    const next = screen.getByRole('button', { name: 'chat.nextPage' });
    fireEvent.click(next);
    fireEvent.click(next);
    rerender(view('a'.repeat(9000)));
    expect(next).toHaveAttribute('aria-disabled', 'true');
    rerender(view('a'.repeat(18000)));
    expect(next).toHaveAttribute('aria-disabled', 'false');
    expect(screen.getByText('a'.repeat(8192))).toBeInTheDocument();
  });
  it('formata a página em leitura e preserva código que atravessa a mudança de página', () => {
    const code = '```txt\n' + 'a'.repeat(8192) + '\n[exemplo](https://example.org)\n```\n\n## Decisão\n\n**Confirmada**';
    render(<ReasoningSection reasoning={code} isExpanded tabNavigationEnabled />, { wrapper: MemoryRouter });
    fireEvent.click(screen.getByRole('button', { name: 'chat.nextPage' }));
    expect(screen.getByRole('heading', { name: 'Decisão' })).toBeVisible();
    expect(screen.getByText('Confirmada').tagName).toBe('STRONG');
    expect(screen.queryByRole('link', { name: 'exemplo' })).toBeNull();
  });
  it('preserva crases literais quando o corte está no meio da linha de código', () => {
    const text = '```\n' + 'a'.repeat(8188) + '```\n[exemplo](https://example.org)\n```';
    render(<ReasoningSection reasoning={text} isExpanded tabNavigationEnabled />, { wrapper: MemoryRouter });
    fireEvent.click(screen.getByRole('button', { name: 'chat.nextPage' }));
    expect(screen.queryByRole('link')).toBeNull();
  });
  it('mantém literal o código de uma citação dividida entre páginas', () => {
    const text = '> ```\n> ' + 'a'.repeat(8192) + '\n> [exemplo](https://example.org)\n> ```';
    render(<ReasoningSection reasoning={text} isExpanded tabNavigationEnabled />, { wrapper: MemoryRouter });
    fireEvent.click(screen.getByRole('button', { name: 'chat.nextPage' }));
    expect(screen.queryByRole('link')).toBeNull();
  });
  it.each(['', '# Título\n\n'])('devolve foco ao controle se o link sair ao concluir (%s)', prefix => {
    const text = prefix + '[fonte](https://example.org) ' + 'a'.repeat(9000);
    const view = (streaming: boolean) => <ReasoningSection reasoning={text} isExpanded tabNavigationEnabled isStreaming={streaming} />;
    const { rerender } = render(view(true), { wrapper: MemoryRouter });
    screen.getByRole('link').focus();
    rerender(view(false));
    expect(screen.getByRole('button', { name: /chat.reasoning/ })).toHaveFocus();
  });
  it('mantém foco no paginador ao terminar o segmento', () => {
    const text = 'a'.repeat(9000);
    const view = (streaming: boolean) => <ReasoningSection reasoning={text} isExpanded isStreaming={streaming} />;
    const { rerender } = render(view(true), { wrapper: MemoryRouter });
    const next = screen.getByRole('button', { name: 'chat.nextPage' });
    next.focus();
    fireEvent.click(next);
    rerender(view(false));
    expect(next).toHaveFocus();
  });
  it('restaura o foco ao reduzir duas páginas a uma', () => {
    const view = (size: number) => <ReasoningSection reasoning={'a'.repeat(size)} isStreaming isExpanded />;
    const { rerender } = render(view(9000));
    screen.getByRole('button', { name: 'chat.nextPage' }).focus();
    rerender(view(8000));
    expect(screen.getByRole('button')).toHaveFocus();
  });
  it('resolve links por referência com a primeira definição do segmento', () => {
    const text = '[id]: https://example.org/original\n\n' + 'a'.repeat(8192) +
      '\n\n[fonte][id]\n\n[id]: https://example.org/outro';
    render(<ReasoningSection reasoning={text} isExpanded tabNavigationEnabled />, { wrapper: MemoryRouter });
    fireEvent.click(screen.getByRole('button', { name: 'chat.nextPage' }));
    expect(screen.getByRole('link', { name: 'fonte' })).toHaveAttribute('href', 'https://example.org/original');
  });
  it.each([16300, 16375])('continua a formatação após cerca fechada no limite de análise (%i)', async size => {
    const text = '```\n' + 'a'.repeat(size) + '\n```\n' + '\n'.repeat(100) + '## Conclusão';
    render(<ReasoningSection reasoning={text} isExpanded tabNavigationEnabled />, { wrapper: MemoryRouter });
    const next = screen.getByRole('button', { name: 'chat.nextPage' });
    fireEvent.click(next);
    fireEvent.click(next);
    expect(await screen.findByRole('heading', { name: 'Conclusão' })).toBeVisible();
  });
  it.each([true, false])('reconhece um delimitador dividido entre páginas (abertura=%s)', opening => {
    const prefix = opening ? '' : '```\n';
    const text = prefix + 'a'.repeat(8190 - prefix.length) + '\n```\n[exemplo](https://example.org)';
    render(<ReasoningSection reasoning={text} isExpanded tabNavigationEnabled />, { wrapper: MemoryRouter });
    fireEvent.click(screen.getByRole('button', { name: 'chat.nextPage' }));
    expect(Boolean(screen.queryByRole('link', { name: 'exemplo' }))).toBe(!opening);
  });
  it('preserva o foco no link quando o streaming acrescenta uma segunda página', () => {
    const view = (tail: string) => (
      <ReasoningSection reasoning={'[fonte](https://example.org)\n\n' + tail} isStreaming isExpanded tabNavigationEnabled />
    );
    const { rerender } = render(view(''), { wrapper: MemoryRouter });
    screen.getByRole('link').focus();
    rerender(view('x'.repeat(9000)));
    expect(screen.getByRole('link')).toHaveFocus();
  });
  it('preserva o foco na seção ao retomar o stream depois de uma ferramenta', () => {
    const view = (streaming: boolean) => (
      <ReasoningSection reasoning="[referência](https://example.com)" isStreaming={streaming} isExpanded tabNavigationEnabled />
    );
    const { rerender } = render(view(false), { wrapper: MemoryRouter });
    const link = screen.getByRole('link');
    link.focus();
    expect(link).toHaveFocus();
    rerender(view(true));
    expect(screen.getByRole('link')).toBe(link);
    expect(link).toHaveFocus();
  });
});
