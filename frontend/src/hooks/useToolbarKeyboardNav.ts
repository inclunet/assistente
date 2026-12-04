import { useEffect, useRef, useState } from 'react';
import { playBumpSound } from '../services/audioFeedback';
import { restoreDefaultFocus } from './useDefaultFocus';
import { isModalOpen } from '../lib/modalRegistry';

/**
 * Hook para gerenciar navegação por teclado em uma toolbar com ARIA
 * Implementa o padrão ARIA Toolbar com roving tabindex:
 * - Tab: foca o elemento atual da toolbar (roving tabindex)
 * - Setas (←→↑↓): navega entre elementos dentro da toolbar
 * - Apenas um elemento tem tabindex="0" por vez
 * @param onFocusContent Callback para focar a área de conteúdo ao pressionar Enter
 *        no campo de busca. Se omitido, usa restoreDefaultFocus() automaticamente.
 */
export const useToolbarKeyboardNav = (onFocusContent?: (() => void) | null) => {
  const toolbarRef = useRef<HTMLDivElement>(null);
  const focusedItemRef = useRef<HTMLElement | null>(null);
  const [focusedIndex, setFocusedIndex] = useState(0);

  const isDisabledItem = (item: HTMLElement) =>
    item.hasAttribute('disabled') || item.getAttribute('aria-disabled') === 'true';

  // Obtém todos os elementos focáveis na toolbar (EXCETO campo de busca para navegação por setas)
  // Itens desabilitados não entram no roving tabindex porque não recebem foco.
  const getFocusableItems = (): HTMLElement[] => {
    if (!toolbarRef.current) return [];
    return Array.from(
      toolbarRef.current.querySelectorAll<HTMLElement>(
        'button, input[type="checkbox"], [role="combobox"], input[role="combobox"]'
      )
    ).filter((item) => !isDisabledItem(item) && !item.closest('[role="menu"]'));
  };

  // Atualiza tabindex de todos os itens (botões e pickers, não o campo de busca)
  const updateTabIndexes = (currentIndex: number) => {
    const items = getFocusableItems();
    if (items.length === 0) {
      return;
    }
    const safeIndex = Math.min(Math.max(currentIndex, 0), items.length - 1);
    items.forEach((item, index) => {
      item.setAttribute('tabindex', index === safeIndex ? '0' : '-1');
    });
    
    // Campo de busca sempre tem tabindex="0" para ser alcançado por Tab
    const searchInput = toolbarRef.current?.querySelector<HTMLInputElement>('.toolbar__search');
    if (searchInput) {
      searchInput.setAttribute('tabindex', '0');
    }
  };

  useEffect(() => {
    const toolbar = toolbarRef.current;
    if (!toolbar) return;

    // Inicializa tabindexes
    updateTabIndexes(focusedIndex);

    const handleKeyDown = (event: KeyboardEvent) => {
      // Apenas processar se o foco está dentro da toolbar
      if (!toolbar.contains(document.activeElement)) return;

      const target = event.target as HTMLElement;
      
      // NÃO interceptar teclas se o foco está dentro de um picker aberto
      // (input com role="combobox" ou listbox)
      const isInsidePicker = 
        target.matches('input[role="combobox"]') ||
        target.closest('[role="listbox"]') !== null ||
        target.closest('.picker-dropdown') !== null;
      
      if (isInsidePicker) {
        // Deixa o picker processar suas próprias teclas
        return;
      }

      // NÃO interceptar teclas se o foco está dentro de um menu aberto
      // (role="menu" ou role="menuitem")
      if (target.closest('[role="menu"]') !== null) {
        return;
      }

      // NÃO interceptar teclas de navegação se o foco está em um campo de texto
      const isTextInput =
        (target.tagName === 'INPUT' && !target.matches('[role="combobox"], [type="checkbox"]')) ||
        target.tagName === 'TEXTAREA' ||
        target.isContentEditable;

      if (isTextInput) {
        if (target.classList.contains('toolbar__search') && event.key === 'Enter') {
          event.preventDefault();
          if (onFocusContent) {
            onFocusContent();
          } else {
            restoreDefaultFocus();
          }
        }
        return;
      }

      const items = getFocusableItems();
      if (items.length === 0) return;

      // Previne comportamento padrão para todas as teclas de navegação na toolbar
      // (mas apenas quando NÃO estamos dentro de um picker)
      if (['ArrowRight', 'ArrowDown', 'ArrowLeft', 'ArrowUp', 'Home', 'End'].includes(event.key)) {
        event.preventDefault();
        event.stopPropagation();
      }

      const currentIndex = items.indexOf(document.activeElement as HTMLElement);
      let nextIndex = currentIndex >= 0 ? currentIndex : focusedIndex;

      switch (event.key) {
        case 'ArrowRight':
        case 'ArrowDown':
          // Não circular: para no último elemento
          if (nextIndex === items.length - 1) {
            playBumpSound(); // Bateu no limite
            return;
          }
          nextIndex = Math.min(nextIndex + 1, items.length - 1);
          break;

        case 'ArrowLeft':
        case 'ArrowUp':
          // Não circular: para no primeiro elemento
          if (nextIndex === 0) {
            playBumpSound(); // Bateu no limite
            return;
          }
          nextIndex = Math.max(nextIndex - 1, 0);
          break;

        case 'Home':
          if (nextIndex === 0) {
            playBumpSound();
            return;
          }
          nextIndex = 0;
          break;

        case 'End':
          if (nextIndex === items.length - 1) {
            playBumpSound();
            return;
          }
          nextIndex = items.length - 1;
          break;

        default:
          return;
      }

      setFocusedIndex(nextIndex);
      updateTabIndexes(nextIndex);
      items[nextIndex]?.focus();
    };

    // Quando um item recebe foco (via clique ou Tab)
    const handleFocusIn = (event: FocusEvent) => {
      const target = event.target as HTMLElement;

      const isTextInput =
        (target.tagName === 'INPUT' && !target.matches('[role="combobox"], [type="checkbox"]')) ||
        target.tagName === 'TEXTAREA' ||
        target.isContentEditable;

      if (isTextInput) return;
      
      const items = getFocusableItems();
      const index = items.indexOf(target);
      if (index >= 0) {
        focusedItemRef.current = target;
        setFocusedIndex(index);
        updateTabIndexes(index);
      }
    };

    const handleFocusOut = (event: FocusEvent) => {
      if (event.relatedTarget) {
        focusedItemRef.current = null;
        return;
      }
      const target = event.target;
      // O WebView pode emitir focusout antes de desconectar o botão removido.
      queueMicrotask(() => {
        if (target instanceof HTMLElement && target.isConnected && focusedItemRef.current === target) {
          focusedItemRef.current = null;
        }
      });
    };

    toolbar.addEventListener('keydown', handleKeyDown);
    toolbar.addEventListener('focusin', handleFocusIn);
    toolbar.addEventListener('focusout', handleFocusOut);

    // Observer para detectar mudanças nos itens (adição/remoção de botões)
    const observer = new MutationObserver(() => {
      updateTabIndexes(focusedIndex);
      const previous = focusedItemRef.current;
      if (!previous || previous.isConnected) return;
      focusedItemRef.current = null;
      if (document.activeElement === document.body && !isModalOpen()
        && !toolbar.closest('[hidden], [inert], [aria-hidden="true"]')) {
        getFocusableItems().find((item) => item.tabIndex === 0)?.focus();
      }
    });

    observer.observe(toolbar, {
      childList: true,
      subtree: true,
      attributes: true,
      attributeFilter: ['disabled'],
    });

    return () => {
      toolbar.removeEventListener('keydown', handleKeyDown);
      toolbar.removeEventListener('focusin', handleFocusIn);
      toolbar.removeEventListener('focusout', handleFocusOut);
      observer.disconnect();
    };
  }, [focusedIndex, onFocusContent]);

  return toolbarRef;
};
