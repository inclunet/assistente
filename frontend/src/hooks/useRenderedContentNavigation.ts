import { useEffect, useLayoutEffect, useRef } from 'react';
import { canReceiveModalFocus } from '../lib/modalRegistry';
import { announce } from './useAnnouncer';

export type RenderedContentNavigationProfile = 'modal' | 'scoped';

interface RenderedContentNavigationBaseOptions {
  /** Container que delimita a superfície renderizada. */
  elementRef: React.RefObject<HTMLElement | null>;
  /** Ativa a semântica de documento e move o foco para o conteúdo. */
  isActive: boolean;
  /** Seletor preferencial do elemento que recebe role=document. */
  contentSelector?: string;
  /** Executado por Escape. No perfil modal normalmente desativa a leitura. */
  onEscape: () => void;
  openAnnouncement?: string;
  closeAnnouncement?: string;
  /** Impede que Escape concorra com um modal interno no topo da tela. */
  shouldHandleEscape?: () => boolean;
  /** Padrão: true no perfil modal e false no perfil scoped. */
  restoreFocusOnDeactivate?: boolean;
  /** Padrão true; false quando o consumidor controla role/tabIndex via React. */
  manageDocumentSemantics?: boolean;
  /** Se false, deixa Escape seguir para um diálogo/overlay ancestral. */
  handleEscape?: boolean;
}

export type UseRenderedContentNavigationOptions =
  RenderedContentNavigationBaseOptions
  & (
    | {
      /** Modal contém interação, exige nome acessível e prende Tab/inert. */
      profile: 'modal';
      dialogLabel: string;
      handleEscapeOutside?: never;
    }
    | {
      /** Scoped permite que Tab e F6 saiam normalmente. */
      profile: 'scoped';
      dialogLabel?: never;
      /** Permite que Escape retorne ao documento mesmo com foco fora da superfície. */
      handleEscapeOutside?: boolean;
    }
  );

interface PreviousElementAttrs {
  role: string | null;
  ariaModal: string | null;
  ariaLabel: string | null;
  tabIndex: string | null;
}

interface PreviousContentAttrs {
  element: HTMLElement;
  role: string | null;
  tabIndex: string | null;
}

const FOCUSABLE_SELECTOR = [
  'button:not(:disabled):not([tabindex="-1"])',
  'a[href]:not([tabindex="-1"])',
  'input:not(:disabled):not([tabindex="-1"])',
  'select:not(:disabled):not([tabindex="-1"])',
  'textarea:not(:disabled):not([tabindex="-1"])',
  '[tabindex]:not([tabindex="-1"])',
].join(', ');

/**
 * Contrato comum para leitura de HTML renderizado.
 *
 * O perfil modal é usado por mensagens individuais e contém Tab/inert. O
 * perfil scoped é usado por documentos do editor: aplica role=document e foco,
 * mas não impede que Tab e F6 alcancem o restante da tela.
 */
export function useRenderedContentNavigation({
  elementRef,
  isActive,
  profile,
  contentSelector,
  onEscape,
  openAnnouncement,
  closeAnnouncement,
  dialogLabel,
  shouldHandleEscape,
  restoreFocusOnDeactivate,
  manageDocumentSemantics = true,
  handleEscapeOutside,
  handleEscape = true,
}: UseRenderedContentNavigationOptions) {
  const previousActiveElement = useRef<HTMLElement | null>(null);
  const previousElementAttrs = useRef<PreviousElementAttrs | null>(null);
  const previousContentAttrs = useRef<PreviousContentAttrs | null>(null);
  const profileRef = useRef(profile);
  const contentSelectorRef = useRef(contentSelector);
  const onEscapeRef = useRef(onEscape);
  const openAnnouncementRef = useRef(openAnnouncement);
  const closeAnnouncementRef = useRef(closeAnnouncement);
  const dialogLabelRef = useRef(dialogLabel);
  const shouldHandleEscapeRef = useRef(shouldHandleEscape);
  const restoreFocusRef = useRef(restoreFocusOnDeactivate ?? profile === 'modal');
  const manageDocumentSemanticsRef = useRef(manageDocumentSemantics);
  const handleEscapeOutsideRef = useRef(
    profile === 'scoped' && Boolean(handleEscapeOutside),
  );
  const handleEscapeRef = useRef(handleEscape);

  profileRef.current = profile;
  contentSelectorRef.current = contentSelector;
  onEscapeRef.current = onEscape;
  openAnnouncementRef.current = openAnnouncement;
  closeAnnouncementRef.current = closeAnnouncement;
  dialogLabelRef.current = dialogLabel;
  shouldHandleEscapeRef.current = shouldHandleEscape;
  restoreFocusRef.current = restoreFocusOnDeactivate ?? profile === 'modal';
  manageDocumentSemanticsRef.current = manageDocumentSemantics;
  handleEscapeOutsideRef.current = profile === 'scoped' && Boolean(handleEscapeOutside);
  handleEscapeRef.current = handleEscape;

  useLayoutEffect(() => {
    const element = elementRef.current;
    if (!element || !isActive) return;

    const activeProfile = profileRef.current;
    previousActiveElement.current = document.activeElement as HTMLElement | null;
    previousElementAttrs.current = {
      role: element.getAttribute('role'),
      ariaModal: element.getAttribute('aria-modal'),
      ariaLabel: element.getAttribute('aria-label'),
      tabIndex: element.getAttribute('tabindex'),
    };

    let releaseIsolation: (() => void) | undefined;
    if (activeProfile === 'modal') {
      const accessibleLabel = dialogLabelRef.current?.trim();
      if (!accessibleLabel) {
        throw new Error('dialogLabel must be a non-empty string for modal rendered content');
      }
      element.setAttribute('role', 'dialog');
      element.setAttribute('aria-modal', 'true');
      element.setAttribute('aria-label', accessibleLabel);
      element.setAttribute('tabindex', '-1');
      releaseIsolation = isolateReading(element);
    }

    const selector = contentSelectorRef.current;
    const contentElement = (
      selector ? element.querySelector<HTMLElement>(selector) : null
    )
      ?? element.querySelector<HTMLElement>('.chat-message__content')
      ?? element.querySelector<HTMLElement>('.chat-message__text');

    const focusTarget = contentElement && contentElement !== element
      ? contentElement
      : element;

    if (contentElement && contentElement !== element) {
      if (manageDocumentSemanticsRef.current) {
        previousContentAttrs.current = {
          element: contentElement,
          role: contentElement.getAttribute('role'),
          tabIndex: contentElement.getAttribute('tabindex'),
        };
        contentElement.setAttribute('role', 'document');
        contentElement.setAttribute('tabindex', '0');
      }
    }

    const focusAndAnnounce = () => {
      if (!focusTarget.isConnected) return;
      focusTarget.focus();
      if (openAnnouncementRef.current) announce(openAnnouncementRef.current);
    };

    focusAndAnnounce();

    return () => {
      releaseIsolation?.();
      if (previousElementAttrs.current) {
        restoreNavigationState(
          element,
          activeProfile,
          previousElementAttrs.current,
          previousContentAttrs.current,
        );
      }
      previousContentAttrs.current = null;
      previousElementAttrs.current = null;
      const previous = previousActiveElement.current;
      if (restoreFocusRef.current && previous?.isConnected && !previous.closest('[hidden], [inert], [aria-hidden="true"]') &&
        (element.contains(document.activeElement) || document.activeElement === document.body)) previous.focus();
    };
  }, [elementRef, isActive]);

  useEffect(() => {
    if (!isActive) return;

    const handleKeyDown = (event: KeyboardEvent) => {
      const element = elementRef.current;
      if (!element) return;
      if (profileRef.current === 'modal' && (event.key === 'Escape' || event.key === 'Tab') && !canReceiveModalFocus(element)) return;

      if (event.key === 'Escape') {
        if (!handleEscapeRef.current) return;
        const activeProfile = profileRef.current;
        let isScopedDefaultArea = false;
        if (activeProfile === 'scoped') {
          const activeElement = document.activeElement;
          if (
            !activeElement
            || (
              !element.contains(activeElement)
              && !handleEscapeOutsideRef.current
            )
          ) return;

          const selector = contentSelectorRef.current;
          const contentElement = (
            selector ? element.querySelector<HTMLElement>(selector) : null
          )
            ?? element.querySelector<HTMLElement>('.chat-message__content')
            ?? element.querySelector<HTMLElement>('.chat-message__text')
            ?? element;
          isScopedDefaultArea = activeElement === contentElement;
        }

        const explicitEscapePolicy = shouldHandleEscapeRef.current;
        if (explicitEscapePolicy) {
          if (!explicitEscapePolicy()) return;
        }
        if (isScopedDefaultArea) {
          event.preventDefault();
          event.stopPropagation();
          return;
        }
        event.preventDefault();
        event.stopPropagation();
        onEscapeRef.current();
        if (closeAnnouncementRef.current) announce(closeAnnouncementRef.current);
        return;
      }

      if (profileRef.current !== 'modal' || event.key !== 'Tab' || event.ctrlKey || event.altKey || event.metaKey) return;

      const focusableElements = Array.from(
        element.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR),
      );
      if (focusableElements.length === 0) {
        event.preventDefault();
        return;
      }

      const firstElement = focusableElements[0];
      const lastElement = focusableElements[focusableElements.length - 1];

      if (event.shiftKey && document.activeElement === firstElement) {
        event.preventDefault();
        lastElement.focus();
      } else if (!event.shiftKey && document.activeElement === lastElement) {
        event.preventDefault();
        firstElement.focus();
      }
    };

    window.addEventListener('keydown', handleKeyDown, true);
    return () => window.removeEventListener('keydown', handleKeyDown, true);
  }, [elementRef, isActive]);
}

function restoreNavigationState(
  element: HTMLElement,
  profile: RenderedContentNavigationProfile,
  previousElement: PreviousElementAttrs,
  previousContent: PreviousContentAttrs | null,
) {
  if (profile === 'modal') {
    restoreAttribute(element, 'role', previousElement.role);
    restoreAttribute(element, 'aria-modal', previousElement.ariaModal);
    restoreAttribute(element, 'aria-label', previousElement.ariaLabel);
    restoreAttribute(element, 'tabindex', previousElement.tabIndex);
  }

  if (previousContent) {
    restoreAttribute(previousContent.element, 'role', previousContent.role);
    restoreAttribute(previousContent.element, 'tabindex', previousContent.tabIndex);
  }
}

function restoreAttribute(element: HTMLElement, attribute: string, value: string | null) {
  if (value === null) {
    element.removeAttribute(attribute);
  } else {
    element.setAttribute(attribute, value);
  }
}

const INERT_ATTR = 'data-rendered-content-inert';

function isolateReading(activeElement: HTMLElement): () => void {
  const owned = new Set<HTMLElement>();
  const branches = new Map<Node, HTMLElement>();
  const observer = new MutationObserver(records => {
    for (const element of owned) {
      if (!element.isConnected) {
        element.removeAttribute('inert');
        element.removeAttribute(INERT_ATTR);
        owned.delete(element);
      }
    }
    for (const record of records) {
      const branch = branches.get(record.target);
      if (branch) applyInert(branch, owned);
    }
  });
  let branch = activeElement;
  while (branch.parentElement) {
    applyInert(branch, owned);
    // Portais novos no body têm seu próprio contrato de modal. Observar só
    // a árvore da leitura evita tornar inerte um diálogo aberto por ela.
    if (branch.parentElement === document.body) break;
    branches.set(branch.parentElement, branch);
    observer.observe(branch.parentElement, { childList: true });
    branch = branch.parentElement;
  }
  return () => {
    observer.disconnect();
    owned.forEach(element => {
      element.removeAttribute('inert');
      element.removeAttribute(INERT_ATTR);
    });
  };
}

function applyInert(activeElement: HTMLElement, owned: Set<HTMLElement>) {
  const parent = activeElement.parentElement;
  if (!parent) return;
  Array.from(parent.children).forEach((sibling) => {
    if (sibling !== activeElement && sibling instanceof HTMLElement && !sibling.hasAttribute('inert')) {
      sibling.setAttribute('inert', '');
      sibling.setAttribute(INERT_ATTR, 'true');
      owned.add(sibling);
    }
  });
}
