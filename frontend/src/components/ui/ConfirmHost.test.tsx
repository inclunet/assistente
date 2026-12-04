import { describe, expect, it, vi } from 'vitest';
import { act, render, screen, fireEvent, waitFor } from '@testing-library/react';
import { ConfirmHost } from './ConfirmHost';
import { requestConfirm } from '../../store/confirmStore';

vi.mock('../../hooks/useAnnouncer', () => ({
  useAnnouncer: () => ({
    announce: vi.fn(),
    announceRequest: vi.fn(),
  }),
}));

vi.mock('../../services/audioFeedback', () => ({
  playSound: vi.fn(),
  SOUND_TYPES: { ALERT: 'alert' },
}));

vi.mock('../../store/settingsStore', () => ({
  useSettingsStore: (selector: (s: { config: { decisionAlertSound: boolean } }) => unknown) =>
    selector({ config: { decisionAlertSound: false } }),
}));

describe('ConfirmHost', () => {
  it('renderiza diálogo na ordem canônica e confirma', async () => {
    render(<ConfirmHost />);
    let response!: Promise<boolean>;
    act(() => { response = requestConfirm({ title: 'Apagar', message: 'Tem certeza' }); });

    expect(screen.getByText('Tem certeza')).toBeInTheDocument();
    expect(screen.getByRole('alertdialog')).toBeInTheDocument();

    const actions = document.querySelector('[data-dialog-actions]');
    expect(actions).not.toBeNull();
    const footerButtons = Array.from(actions!.querySelectorAll('button'));
    expect(footerButtons.map((b) => b.getAttribute('aria-label'))).toEqual([
      'Confirmar',
      'Cancelar',
    ]);

    fireEvent.click(screen.getByRole('button', { name: 'Confirmar' }));
    await expect(response).resolves.toBe(true);
  });

  it.each(['Confirmar', 'Cancelar'])('volta ao acionador estável quando o item do menu é desmontado após %s', async (choice) => {
    const view = (menuOpen: boolean) => (
      <>
        <button>Coluna</button>
        {menuOpen && <button role="menuitem">Ação de coluna</button>}
        <ConfirmHost />
      </>
    );
    const { container, rerender } = render(view(true));
    container.id = 'root';
    const anchor = screen.getByRole('button', { name: 'Coluna' });
    screen.getByRole('menuitem', { name: 'Ação de coluna' }).focus();

    let response!: Promise<boolean>;
    act(() => {
      response = requestConfirm({ title: 'Ação', message: 'Tem certeza', restoreFocusTo: anchor });
    });
    expect(container).toHaveAttribute('inert');
    rerender(view(false));
    fireEvent.click(screen.getByRole('button', { name: choice }));

    await expect(response).resolves.toBe(choice === 'Confirmar');
    await waitFor(() => expect(anchor).toHaveFocus());
  });
});
