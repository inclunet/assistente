import { create } from 'zustand';
import type { DecisionReadingRegion } from '../components/ui/DecisionDialog';
import { restoreDefaultFocus } from '../hooks/useDefaultFocus';
import { isModalOpen, isTopmostModal } from '../lib/modalRegistry';

export type ConfirmVariant = 'danger' | 'warning' | 'info';

export interface ConfirmOptions {
  signal?: AbortSignal;
  title: string;
  message: string;
  readingRegions?: readonly DecisionReadingRegion[];
  confirmText?: string;
  cancelText?: string;
  variant?: ConfirmVariant;
  /** Acionador estável quando a ação veio de um controle que será desmontado. */
  restoreFocusTo?: HTMLElement;
}

export interface ConfirmRequest extends Required<Pick<ConfirmOptions, 'title' | 'message'>>, Pick<ConfirmOptions, 'readingRegions'> {
  id: string;
  confirmText: string;
  cancelText: string;
  variant: ConfirmVariant;
}

interface ConfirmInternal {
  request: ConfirmRequest;
  resolve: (value: boolean) => void;
  restoreFocusTo: HTMLElement | null;
}

const queue: ConfirmInternal[] = [];
let activeInternal: ConfirmInternal | null = null;

function nextId(): string {
  try {
    return crypto.randomUUID();
  } catch {
    return `confirm-${Date.now()}-${Math.random().toString(16).slice(2)}`;
  }
}

function safeRestoreFocus(el: HTMLElement | null) {
  requestAnimationFrame(() => {
    const modalOpen = isModalOpen();
    if (modalOpen) {
      const owner = el?.closest?.('[data-modal-id]')?.getAttribute('data-modal-id');
      if (!owner || !isTopmostModal(owner)) return;
    }

    const activeElement = document.activeElement as HTMLElement | null;
    // O Modal pode focar seu próprio contêiner enquanto o diálogo filho fecha.
    const onOwnerContainer = modalOpen && activeElement === el?.closest?.('.modal-content');
    const focusIsIdle = !activeElement || activeElement === document.body || onOwnerContainer || !document.contains(activeElement);
    if (!focusIsIdle && activeElement !== el) return;

    try {
      const targetIsUsable = Boolean(
        el
        && document.contains(el)
        && !el.matches?.(':disabled, [aria-disabled="true"]')
        && !el.closest?.('[hidden], [aria-hidden="true"], [inert]'),
      );
      if (targetIsUsable) {
        el?.focus();
        if (document.activeElement === el) return;
      }
    } catch {
      // O fallback abaixo cobre alvo inválido ou focus() rejeitado.
    }
    if (!modalOpen) restoreDefaultFocus();
  });
}

function showNext() {
  if (activeInternal) return;
  const next = queue.shift();
  if (!next) return;
  activeInternal = next;
  useConfirmStore.setState({ active: next.request });
}

interface ConfirmUIState {
  active: ConfirmRequest | null;
  respond: (confirmed: boolean) => void;
  cancel: () => void;
  confirm: () => void;
}

export const useConfirmStore = create<ConfirmUIState>(() => ({
  active: null,
  respond: (confirmed) => {
    const internal = activeInternal;
    activeInternal = null;
    useConfirmStore.setState({ active: null });

    if (internal) {
      internal.resolve(confirmed);
      safeRestoreFocus(internal.restoreFocusTo);
    }

    showNext();
  },
  cancel: () => useConfirmStore.getState().respond(false),
  confirm: () => useConfirmStore.getState().respond(true),
}));

export function requestConfirm(options: ConfirmOptions): Promise<boolean> {
  if (options.signal?.aborted) return Promise.resolve(false);
  const request: ConfirmRequest = {
    id: nextId(),
    title: options.title,
    message: options.message,
    confirmText: options.confirmText ?? 'Confirmar',
    cancelText: options.cancelText ?? 'Cancelar',
    variant: options.variant ?? 'danger',
    readingRegions: options.readingRegions,
  };

  const restoreFocusTo = options.restoreFocusTo ?? (document.activeElement as HTMLElement | null);

  return new Promise<boolean>((resolve) => {
    const signal = options.signal;
    const internal = {request, restoreFocusTo, resolve: (answer: boolean) => {
      signal?.removeEventListener('abort', abort);
      resolve(answer);
    }};
    function abort() {
      if (activeInternal === internal) {
        activeInternal = null;
        useConfirmStore.setState({active: null});
      } else {
        const index = queue.indexOf(internal);
        if (index < 0) return;
        queue.splice(index, 1);
      }
      internal.resolve(false);
      showNext();
    }
    signal?.addEventListener('abort', abort, {once: true});
    queue.push(internal);
    showNext();
  });
}
