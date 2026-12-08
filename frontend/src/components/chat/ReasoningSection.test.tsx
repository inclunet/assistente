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
    const { rerender } = render(view(text, false));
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
  it('preserva o foco na seção ao retomar o stream depois de uma ferramenta', () => {
    const view = (streaming: boolean) => (
      <ReasoningSection reasoning="[referência](https://example.com)" isStreaming={streaming} isExpanded tabNavigationEnabled />
    );
    const { rerender } = render(view(false), { wrapper: MemoryRouter });
    const link = screen.getByRole('link');
    link.focus();
    expect(link).toHaveFocus();
    rerender(view(true));
    expect(screen.getByRole('button')).toHaveFocus();
    expect(screen.queryByRole('link')).toBeNull();
  });
});
