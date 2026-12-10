import { describe, expect, it, vi } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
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

  it('apresenta uma única identificação de raciocínio em andamento', () => {
    render(<ReasoningSection reasoning="" isStreaming tabNavigationEnabled />);
    const button = screen.getByRole('button', { name: 'chat.thinking', expanded: false });
    expect(button.parentElement).not.toHaveAttribute('aria-label');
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
  it('lê todo o segmento sem paginação e mantém o foco durante o streaming', async () => {
    const prefix = 'a'.repeat(8191) + '💡';
    const fixture = ('x'.repeat(99) + '\n').repeat(4800);
    const view = (text: string) => <ReasoningSection reasoning={text} isStreaming isExpanded tabNavigationEnabled />;
    const { rerender } = render(view(prefix), { wrapper: MemoryRouter });
    const button = screen.getByRole('button');
    button.focus();
    rerender(view(prefix + fixture + 'fim'));
    await waitFor(() => expect(screen.getByRole('region').textContent).toContain('fim'));
    expect(screen.getByRole('region').textContent).toContain('💡');
    expect(button).toHaveFocus();
  });
  it('mantém uma palavra contínua na fronteira entre lotes literais', () => {
    const text = 'x'.repeat(8189) + 'palavra ' + 'y'.repeat(10000);
    render(<ReasoningSection reasoning={text} isExpanded isStreaming />, { wrapper: MemoryRouter });
    const spans = screen.getByRole('region').querySelectorAll('span.reasoning-section__text');
    expect(spans[0].textContent?.endsWith('pal')).toBe(true);
    expect(spans[0].nextSibling).toBe(spans[1]);
    expect(spans[1].textContent?.startsWith('avra ')).toBe(true);
  });
  it('substitui o conteúdo visível ao reduzir ou ampliar o texto', () => {
    const view = (text: string) => <ReasoningSection reasoning={text} isStreaming isExpanded />;
    const { rerender } = render(view('a'.repeat(18000)), { wrapper: MemoryRouter });
    rerender(view('novo'));
    expect(screen.getByRole('region')).toHaveTextContent(/^novo$/);
    rerender(view('fim'.repeat(3000)));
    expect(screen.getByRole('region')).toHaveTextContent('fim'.repeat(3000));
  });
  it('formata a página em leitura e preserva código que atravessa a mudança de página', () => {
    const code = '```txt\n' + 'a'.repeat(8192) + '\n[exemplo](https://example.org)\n```\n\n## Decisão\n\n**Confirmada**';
    render(<ReasoningSection reasoning={code} isExpanded tabNavigationEnabled />, { wrapper: MemoryRouter });
    expect(screen.getByRole('heading', { name: 'Decisão' })).toBeVisible();
    expect(screen.getByText('Confirmada').tagName).toBe('STRONG');
    expect(screen.queryByRole('link', { name: 'exemplo' })).toBeNull();
  });
  it('preserva crases literais quando o corte está no meio da linha de código', () => {
    const text = '```\n' + 'a'.repeat(8188) + '```\n[exemplo](https://example.org)\n```';
    render(<ReasoningSection reasoning={text} isExpanded tabNavigationEnabled />, { wrapper: MemoryRouter });
    expect(screen.queryByRole('link')).toBeNull();
  });
  it('mantém literal o código de uma citação dividida entre páginas', () => {
    const text = '> ```\n> ' + 'a'.repeat(8192) + '\n> [exemplo](https://example.org)\n> ```';
    render(<ReasoningSection reasoning={text} isExpanded tabNavigationEnabled />, { wrapper: MemoryRouter });
    expect(screen.queryByRole('link')).toBeNull();
  });
  it.each(['', '# Título\n\n'])('devolve foco ao controle se o link sair ao concluir (%s)', prefix => {
    const text = prefix + '[fonte](https://example.org) ' + 'a'.repeat(9000);
    const view = (streaming: boolean) => <ReasoningSection reasoning={text} isExpanded tabNavigationEnabled isStreaming={streaming} />;
    const { rerender } = render(view(true), { wrapper: MemoryRouter });
    screen.getByRole('link').focus();
    rerender(view(false));
    expect(screen.getByRole('link')).toHaveFocus();
  });
  it('preserva o foco ao concluir e ao recolher um segmento longo', () => {
    const view = (streaming: boolean, expanded: boolean) => <ReasoningSection reasoning={'[link](https://example.org) ' + 'a'.repeat(9000)} isExpanded={expanded} isStreaming={streaming} tabNavigationEnabled />;
    const { rerender } = render(view(true, true), { wrapper: MemoryRouter });
    screen.getByRole('link').focus();
    rerender(view(false, true));
    expect(screen.getByRole('link')).toHaveFocus();
    rerender(view(false, false));
    expect(screen.getByRole('button')).toHaveFocus();
  });
  it.each([0, 9000])('não cria link para endereço cortado após %i caracteres', offset => {
    const address = 'https://example.org';
    const start = 'x'.repeat(offset) + '\n\n[ir][id]\n\n';
    const definition = '\n\n[id]: ' + address;
    const text = start + ' '.repeat(16384 - start.length - definition.length) + definition + '.invalid/path';
    render(<ReasoningSection reasoning={text} isExpanded isStreaming tabNavigationEnabled />, { wrapper: MemoryRouter });
    expect(screen.queryByRole('link')).toBeNull();
  });
  it('resolve links por referência com a primeira definição do segmento', () => {
    const text = '[id]: https://example.org/original\n\n' + 'a'.repeat(8192) +
      '\n\n[fonte][id]\n\n[id]: https://example.org/outro';
    render(<ReasoningSection reasoning={text} isExpanded tabNavigationEnabled />, { wrapper: MemoryRouter });
    expect(screen.getByRole('link', { name: 'fonte' })).toHaveAttribute('href', 'https://example.org/original');
  });
  it.each([16300, 16375])('continua a formatação após cerca fechada no limite de análise (%i)', async size => {
    const text = '```\n' + 'a'.repeat(size) + '\n```\n' + '\n'.repeat(100) + '## Conclusão';
    render(<ReasoningSection reasoning={text} isExpanded tabNavigationEnabled />, { wrapper: MemoryRouter });
    expect(await screen.findByRole('heading', { name: 'Conclusão' })).toBeVisible();
  });
  it.each([true, false])('reconhece um delimitador dividido entre páginas (abertura=%s)', opening => {
    const prefix = opening ? '' : '```\n';
    const text = prefix + 'a'.repeat(8190 - prefix.length) + '\n```\n[exemplo](https://example.org)';
    render(<ReasoningSection reasoning={text} isExpanded tabNavigationEnabled />, { wrapper: MemoryRouter });
    expect(Boolean(screen.queryByRole('link', { name: 'exemplo' }))).toBe(!opening);
  });
  it('preserva o foco no link quando o streaming acrescenta uma segunda página', () => {
    const view = (tail: string) => (
      <ReasoningSection reasoning={'[fonte](https://example.org)\n\n' + tail} isStreaming isExpanded tabNavigationEnabled />
    );
    const { rerender } = render(view(''), { wrapper: MemoryRouter });
    screen.getByRole('link').focus();
    for (const size of [9000, 20000]) {
      rerender(view('x'.repeat(size)));
      expect(screen.getByRole('link')).toHaveFocus();
    }
  });
  it('preserva o primeiro destino e o foco enquanto indexa o segmento concluído', async () => {
    const text = '[ir][id]\n\n' + 'x'.repeat(8200) + '\n\n[id]: https://example.org/primeiro\n\n'
      + ('x'.repeat(400) + '\n\n').repeat(80) + '[id]: https://example.org/outro\n\n## Fim';
    const view = (streaming: boolean) => <ReasoningSection reasoning={text} isExpanded tabNavigationEnabled isStreaming={streaming} />;
    const { rerender } = render(view(true), { wrapper: MemoryRouter });
    const link = screen.getByRole('link', { name: 'ir' });
    link.focus();
    rerender(view(false));
    expect(link).toHaveFocus();
    expect(link).toHaveAttribute('href', 'https://example.org/primeiro');
    await screen.findByRole('heading', { name: 'Fim' });
    expect(screen.getByRole('link', { name: 'ir' })).toHaveFocus();
    expect(screen.getByRole('link', { name: 'ir' })).toHaveAttribute('href', 'https://example.org/primeiro');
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
