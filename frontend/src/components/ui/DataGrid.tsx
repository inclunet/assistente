import { useState, useEffect, useLayoutEffect, useRef, useCallback, useId } from 'react';
import { defaultRangeExtractor, useVirtualizer, type Range, type VirtualItem } from '@tanstack/react-virtual';
import { useTranslation } from 'react-i18next';
import { ContextMenu, MenuItem } from './menu';
import { useAnchoredContextMenu } from '../../hooks/useAnchoredContextMenu';
import { useAnnouncer } from '../../hooks/useAnnouncer';
import { playBumpSound } from '../../services/audioFeedback';
import './DataGrid.css';

// Tempo em ms para permitir nova tentativa de onNearEnd se uma carga incremental falhar.
const NEAR_END_SIGNAL_RESET_DELAY_MS = 1000;
// Distância em px até o fim visível do grid para iniciar carregamento incremental.
const NEAR_END_SCROLL_THRESHOLD_PX = 160;

export interface DataGridColumn<T = unknown> {
  key: string;
  label: string;
  width?: string;
  truncate?: boolean;
  action?: boolean;
  /** Executa onCellAction por Enter/Espaço sem substituir o conteúdo formatado da célula. */
  keyboardAction?: boolean;
  /** Render the cell value as a button that activates its row. */
  activatesRow?: (item: T) => boolean;
  actionIcon?: string;
  cellLabel?: (item: T) => string;
  actionLabel?: string; // Texto acessível para leitores de tela (ex: "Abrir", "Editar", "Excluir")
  editable?: boolean;
  selectionToggle?: boolean;
  format?: (value: unknown, item: T) => string | React.ReactNode;
}

export interface GridFocusTarget {
  itemId?: string | number;
  rowIndex?: number;
  colIndex?: number;
}

export type GridFocusRequest = (target?: GridFocusTarget) => boolean;

/**
 * Ponto de entrada de Tab do grid: o container antes do primeiro foco, depois
 * a célula ativa. Serve como `initialFocusSelector` de um `Modal`.
 */
export const DATAGRID_ENTRY_SELECTOR =
  '[role="grid"][tabindex="0"], [role="grid"] [role="gridcell"][tabindex="0"]';

export interface DataGridProps<T = unknown> {
  items: T[];
  columns: DataGridColumn<T>[];
  label?: string;
  autoFocusOnMount?: boolean;
  getItemId?: (item: T) => string | number;
  selectedIds?: Set<string | number>;
  multiSelect?: boolean;
  selectionMode?: 'list' | 'checkbox';
  onSelectionChange?: (selectedIds: Set<string | number>) => void;
  onActivate?: (item: T, rowIndex: number) => void;
  /** F2/Delete are handled by the registered application command surface. */
  commandManagedActions?: boolean;
  onDelete?: (item: T, rowIndex: number) => void;
  onCellAction?: (item: T, column: DataGridColumn<T>, rowIndex: number, colIndex: number) => void;
  onCellEdit?: (item: T, column: DataGridColumn<T>, newValue: string, rowIndex: number, colIndex: number) => void;
  onGridReady?: (requestFocus: GridFocusRequest) => void;
  onEmptyFocus?: () => boolean | void;
  onMoveItem?: (fromIndex: number, toIndex: number) => void;
  onFocusChange?: (item: T | null, rowIndex: number) => void;
  /** Render visible rows while keeping absolute keyboard and ARIA positions. */
  virtualizeRows?: boolean;
  onNearEnd?: () => void;
  nearEndThreshold?: number;
  /** In checkbox mode, blocked rows remain readable and can be deselected. */
  canCheckItem?: (item: T) => boolean;
  onItemToggle?: (item: T, rowIndex: number) => void;
  className?: string;
  showHeader?: boolean;
  /**
   * Função que retorna as ações contextuais para um item (linha) do grid.
   * Usada para o menu de contexto e coluna de ações.
   */
  getRowActions?: (item: T, trigger?: HTMLElement) => MenuItem[];
}

export function DataGrid<T = unknown>({
  items,
  columns,
  label,
  autoFocusOnMount = true,
  getItemId = (item: T) => (item as { id?: string | number }).id ?? '',
  selectedIds,
  multiSelect = false,
  selectionMode = 'list',
  onSelectionChange,
  onActivate,
  onDelete,
  commandManagedActions = false,
  onCellAction,
  onCellEdit,
  onGridReady,
  onEmptyFocus,
  onMoveItem,
  onFocusChange,
  onNearEnd,
  nearEndThreshold = 8,
  virtualizeRows = false,
  canCheckItem,
  onItemToggle,
  className,
  showHeader = true,
  getRowActions,
}: DataGridProps<T>) {
  const { t } = useTranslation();
  const gridLabel = label ?? t('ui.dataGrid.defaultLabel');
  const { announce: announceGlobally } = useAnnouncer();
  // Foco lazy: começa em -1 (nenhuma linha focada).
  // Só inicializa quando o grid recebe foco real do usuário.
  // Isso evita que leitores de tela leiam o conteúdo ao montar/remontar.
  const [focusedRow, setFocusedRow] = useState(-1);
  const [focusedCol, setFocusedCol] = useState(0);
  const [editingRow, setEditingRow] = useState(-1);
  const [editingCol, setEditingCol] = useState(-1);
  const [editValue, setEditValue] = useState('');
  const editingSessionRef = useRef<{ rowIndex: number; colIndex: number; value: string } | null>(null);
  const [localSelectedIds, setLocalSelectedIds] = useState<Set<string | number>>(new Set(selectedIds || []));
  
  const gridRef = useRef<HTMLDivElement>(null);
  const bodyRef = useRef<HTMLDivElement>(null);
  const editInputRef = useRef<HTMLInputElement>(null);
  const instructionsId = useId().replace(/[^a-zA-Z0-9_-]/g, '') + '-instructions';
  const cellRefs = useRef<Map<string, HTMLDivElement>>(new Map());
  const focusTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const blurFrameRef = useRef<number | null>(null);
  const mountedRef = useRef(true);
  const hasInitializedRef = useRef(false);
  // Indica que o grid já recebeu foco pelo menos uma vez
  const hasReceivedFocusRef = useRef(false);
  const focusedItemIdRef = useRef<string | number | null>(null);
  const gridOwnsFocusRef = useRef(false);
  const onFocusChangeRef = useRef(onFocusChange);
  onFocusChangeRef.current = onFocusChange;
  const onNearEndRef = useRef(onNearEnd);
  onNearEndRef.current = onNearEnd;
  const itemsLengthRef = useRef(items.length);
  itemsLengthRef.current = items.length;
  const itemsRef = useRef(items);
  itemsRef.current = items;
  const columnsLengthRef = useRef(columns.length);
  columnsLengthRef.current = columns.length;
  const getItemIdRef = useRef(getItemId);
  getItemIdRef.current = getItemId;
  const onEmptyFocusRef = useRef(onEmptyFocus);
  onEmptyFocusRef.current = onEmptyFocus;
  const focusedRowRef = useRef(focusedRow);
  const focusedColRef = useRef(focusedCol);
  const nearEndSignalRef = useRef<number | null>(null);
  const scrollNearEndSignalRef = useRef<number | null>(null);
  const scrollNearEndTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const hasNearEndInteractionRef = useRef(false);

  const isCheckboxMode = selectionMode === 'checkbox';
  const isMultiSelect = multiSelect || isCheckboxMode;

  const rowCount = items.length;
  const columnCount = columns.length;
  const virtual = virtualizeRows && rowCount > 50;
  const rangeExtractor = useCallback((range: Range) => {
    const visible = defaultRangeExtractor(range);
    if (focusedRow < 0 || focusedRow >= range.count || visible.includes(focusedRow)) return visible;
    return [...visible, focusedRow].sort((a, b) => a - b);
  }, [focusedRow]);
  const rowVirtualizer = useVirtualizer({
    enabled: virtual,
    count: rowCount,
    getScrollElement: () => bodyRef.current,
    getItemKey: useCallback((index: number) => getItemIdRef.current(items[index]), [items]),
    estimateSize: () => 48,
    overscan: 8,
    rangeExtractor,
  });

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      if (focusTimerRef.current) {
        clearTimeout(focusTimerRef.current);
      }
      if (blurFrameRef.current !== null) {
        cancelAnimationFrame(blurFrameRef.current);
      }
      if (scrollNearEndTimerRef.current) {
        clearTimeout(scrollNearEndTimerRef.current);
      }
    };
  }, []);

  const markScrollNearEndSignaled = useCallback(function markNearEndSignaled(itemCount: number) {
    scrollNearEndSignalRef.current = itemCount;
    if (scrollNearEndTimerRef.current) {
      clearTimeout(scrollNearEndTimerRef.current);
    }
    scrollNearEndTimerRef.current = setTimeout(() => {
      if (scrollNearEndSignalRef.current === itemCount) {
        scrollNearEndSignalRef.current = null;
      }
      if (nearEndSignalRef.current === itemCount) {
        nearEndSignalRef.current = null;
      }
      scrollNearEndTimerRef.current = null;
      if (
        onNearEndRef.current &&
        hasNearEndInteractionRef.current &&
        itemsLengthRef.current === itemCount &&
        bodyRef.current
      ) {
        const target = bodyRef.current;
        const remaining = target.scrollHeight - target.scrollTop - target.clientHeight;
        if (remaining <= NEAR_END_SCROLL_THRESHOLD_PX) {
          scrollNearEndSignalRef.current = itemCount;
          nearEndSignalRef.current = itemCount;
          onNearEndRef.current();
          markNearEndSignaled(itemCount);
        }
      }
    }, NEAR_END_SIGNAL_RESET_DELAY_MS);
  }, []);

  const announce = (message: string) => {
    // Só anuncia quando o grid (ou algo dentro dele) tem foco.
    // Evita anúncios indesejados quando o componente monta em
    // background (ex: troca de abas com lazy loading).
    if (!gridRef.current?.contains(document.activeElement)) return;

    announceGlobally(message);
  };

  // Sincroniza selectedIds externo com estado local
  useEffect(() => {
    if (selectedIds) {
      setLocalSelectedIds(new Set(selectedIds));
    }
  }, [selectedIds ? Array.from(selectedIds).join(',') : '']);

  // Mantém refs de focusedRow/Col atualizadas
  useEffect(() => {
    focusedRowRef.current = focusedRow;
    focusedColRef.current = focusedCol;
  }, [focusedRow, focusedCol]);

  // Função auxiliar para focar célula - chamada explicitamente quando necessário
  const focusCell = useCallback((row: number, col: number) => {
    const cellKey = `${row}-${col}`;
    const cellElement = cellRefs.current.get(cellKey);
    if (mountedRef.current && cellElement && document.activeElement !== cellElement) {
      cellElement.scrollIntoView({ block: 'nearest', inline: 'nearest' });
      cellElement.focus();
    }
  }, []);

  const clearScheduledCellFocus = useCallback(() => {
    if (focusTimerRef.current) {
      clearTimeout(focusTimerRef.current);
      focusTimerRef.current = null;
    }
  }, []);

  const scheduleFocusCell = useCallback((row: number, col: number) => {
    clearScheduledCellFocus();
    focusTimerRef.current = setTimeout(() => {
      focusTimerRef.current = null;
      focusCell(row, col);
    }, 0);
  }, [clearScheduledCellFocus, focusCell]);

  const requestGridFocus = useCallback<GridFocusRequest>((target = {}) => {
    clearScheduledCellFocus();
    if (!mountedRef.current) {
      return onEmptyFocusRef.current?.() ?? false;
    }
    const currentItems = itemsRef.current;
    const currentColumnCount = columnsLengthRef.current;
    if (currentItems.length === 0 || currentColumnCount === 0) {
      return onEmptyFocusRef.current?.() ?? false;
    }

    let row = target.itemId === undefined
      ? -1
      : currentItems.findIndex((item) => getItemIdRef.current(item) === target.itemId);
    if (row < 0) {
      row = Math.min(
        Math.max(target.rowIndex ?? focusedRowRef.current ?? 0, 0),
        currentItems.length - 1,
      );
    }
    const col = Math.min(
      Math.max(target.colIndex ?? focusedColRef.current ?? 0, 0),
      currentColumnCount - 1,
    );

    hasReceivedFocusRef.current = true;
    gridOwnsFocusRef.current = true;
    focusedRowRef.current = row;
    focusedColRef.current = col;
    const previousId = focusedItemIdRef.current;
    const nextItem = currentItems[row];
    focusedItemIdRef.current = getItemIdRef.current(nextItem);
    setFocusedRow(row);
    setFocusedCol(col);
    if (focusedItemIdRef.current !== previousId) {
      onFocusChangeRef.current?.(nextItem, row);
    }
    scheduleFocusCell(row, col);
    return true;
  }, [clearScheduledCellFocus, scheduleFocusCell]);

  useEffect(() => {
    onGridReady?.(requestGridFocus);
    return () => {
      onGridReady?.(() => false);
    };
  }, [onGridReady, requestGridFocus]);

  const focusCurrentCell = useCallback(() => {
    requestGridFocus({
      rowIndex: focusedRowRef.current,
      colIndex: focusedColRef.current,
    });
  }, [requestGridFocus]);

  // Ativa o foco lazy: marca o grid como "já recebeu foco" e
  // posiciona focusedRow/Col. Chamada no primeiro foco real do usuário.
  const activateFocus = useCallback((row: number, col: number) => {
    hasReceivedFocusRef.current = true;
    gridOwnsFocusRef.current = true;
    hasNearEndInteractionRef.current = true;
    setFocusedRow(row);
    setFocusedCol(col);
    focusedRowRef.current = row;
    focusedColRef.current = col;
    scheduleFocusCell(row, col);
  }, [scheduleFocusCell]);

  // Foca no grid quando os dados chegam, sem deixar callback tardio após
  // unmount e sem interromper quem já está em outro controle.
  useEffect(() => {
    if (!autoFocusOnMount || items.length === 0 || hasInitializedRef.current) return;
    hasInitializedRef.current = true;
    const activeElement = document.activeElement;
    const isFocusIdle = !activeElement || activeElement === document.body;
    const isInsideGrid = gridRef.current?.contains(activeElement);
    if (isFocusIdle || isInsideGrid) {
      activateFocus(0, 0);
    }
  }, [activateFocus, autoFocusOnMount, items.length]);

  // Reconcilia a posição lógica antes dos efeitos passivos. Se o item focado
  // sumiu, mantém o índice (ou usa o anterior para a última linha), preserva a
  // coluna dentro dos limites e só move o foco DOM se o grid ainda era a origem.
  useLayoutEffect(() => {
    if (focusedRowRef.current < 0 || focusedItemIdRef.current === null) return;

    const currentItems = itemsRef.current;
    if (currentItems.length === 0 || columnsLengthRef.current === 0) {
      focusedRowRef.current = -1;
      focusedItemIdRef.current = null;
      setFocusedRow(-1);
      onFocusChangeRef.current?.(null, -1);
      if (gridOwnsFocusRef.current) {
        gridOwnsFocusRef.current = false;
        clearScheduledCellFocus();
        onEmptyFocusRef.current?.();
      }
      return;
    }

    const previousId = focusedItemIdRef.current;
    const previousRow = focusedRowRef.current;
    const existingIndex = currentItems.findIndex((item) => getItemIdRef.current(item) === previousId);
    const nextRow = existingIndex >= 0
      ? existingIndex
      : Math.min(Math.max(previousRow, 0), currentItems.length - 1);
    const nextCol = Math.min(Math.max(focusedColRef.current, 0), columnsLengthRef.current - 1);
    const nextItem = currentItems[nextRow];
    const nextId = getItemIdRef.current(nextItem);
    const positionChanged = nextRow !== previousRow || nextCol !== focusedColRef.current;
    const itemChanged = nextId !== previousId;

    if (!positionChanged && !itemChanged) return;

    focusedRowRef.current = nextRow;
    focusedColRef.current = nextCol;
    focusedItemIdRef.current = nextId;
    setFocusedRow(nextRow);
    setFocusedCol(nextCol);
    if (itemChanged) {
      onFocusChangeRef.current?.(nextItem, nextRow);
    }
    if (gridOwnsFocusRef.current) {
      scheduleFocusCell(nextRow, nextCol);
    }
  }, [items, columns.length, clearScheduledCellFocus, scheduleFocusCell]);

  // Rastreia qual item está focado por ID e notifica o pai.
  // Só notifica quando o ID do item focado realmente mudou, para evitar
  // loops infinitos quando `items` é recriado com mesmos dados.
  // Não notifica enquanto o grid não recebeu foco (focusedRow === -1).
  useEffect(() => {
    if (focusedRow < 0) return; // Foco lazy: ainda não ativado
    if (items.length > 0 && focusedRow < items.length) {
      const newId = getItemId(items[focusedRow]);
      if (newId !== focusedItemIdRef.current) {
        focusedItemIdRef.current = newId;
        onFocusChangeRef.current?.(items[focusedRow], focusedRow);
      }
      if (onNearEndRef.current && items.length - focusedRow <= nearEndThreshold) {
        if (nearEndSignalRef.current !== items.length) {
          nearEndSignalRef.current = items.length;
          markScrollNearEndSignaled(items.length);
          onNearEndRef.current?.();
        }
      } else {
        nearEndSignalRef.current = null;
      }
    } else if (items.length === 0 && focusedItemIdRef.current !== null) {
      focusedItemIdRef.current = null;
      onFocusChangeRef.current?.(null, -1);
    }
  }, [focusedRow, items, getItemId, nearEndThreshold, markScrollNearEndSignaled]);

  const handleBodyScroll = useCallback((event: React.UIEvent<HTMLDivElement>) => {
    if (!onNearEndRef.current) return;
    hasNearEndInteractionRef.current = true;
    const target = event.currentTarget;
    const remaining = target.scrollHeight - target.scrollTop - target.clientHeight;
    if (remaining <= NEAR_END_SCROLL_THRESHOLD_PX) {
      if (scrollNearEndSignalRef.current === items.length || nearEndSignalRef.current === items.length) return;
      markScrollNearEndSignaled(items.length);
      nearEndSignalRef.current = items.length;
      onNearEndRef.current();
    } else {
      scrollNearEndSignalRef.current = null;
    }
  }, [items.length, markScrollNearEndSignaled]);

  useEffect(() => {
    if (!onNearEndRef.current || !bodyRef.current || items.length === 0 || !hasNearEndInteractionRef.current) return;
    const target = bodyRef.current;
    const remaining = target.scrollHeight - target.scrollTop - target.clientHeight;
    if (remaining <= NEAR_END_SCROLL_THRESHOLD_PX) {
      if (scrollNearEndSignalRef.current === items.length || nearEndSignalRef.current === items.length) return;
      markScrollNearEndSignaled(items.length);
      nearEndSignalRef.current = items.length;
      onNearEndRef.current();
    } else {
      scrollNearEndSignalRef.current = null;
    }
  }, [items.length, markScrollNearEndSignaled]);

  // Foca no input ao editar
  useEffect(() => {
    if (editingRow >= 0 && editInputRef.current) {
      editInputRef.current.focus();
      editInputRef.current.select();
    }
  }, [editingRow, editingCol]);

  const {
    menu: contextMenu,
    openForTrigger: openContextMenuForTrigger,
    openAtPoint: openContextMenuAtPoint,
    closeMenu: closeContextMenu,
    onSelectItem: onContextMenuSelectItem,
  } = useAnchoredContextMenu({
    onAfterSelect: focusCurrentCell,
    onAfterDismiss: focusCurrentCell,
    restoreTriggerFocusOnDismiss: false,
    restoreTriggerFocusOnSelect: false,
  });

  // Handler de clique direito na linha
  const normalizeRowActions = useCallback((actions: MenuItem[]): MenuItem[] => {
    return actions.map((action) => ({
      ...action,
      action: action.action ?? (action as MenuItem & { onClick?: () => void }).onClick,
      submenu: action.submenu ? normalizeRowActions(action.submenu) : undefined,
    }));
  }, []);

  const handleRowContextMenu = (item: T, rowIndex: number) => (event: React.MouseEvent) => {
    if (!getRowActions) return;
    event.preventDefault();
    event.stopPropagation();
    const cellElement = (event.target as HTMLElement).closest<HTMLElement>('[role="gridcell"]') ?? cellRefs.current.get(`${rowIndex}-0`);
    const rawActions = getRowActions(item, cellElement);
    const actions = rawActions ? normalizeRowActions(rawActions) : rawActions;
    if (!actions || actions.length === 0) return;
    // A click on another row changes the target of both the menu and the toolbar.
    const colIndex = Number(cellElement?.getAttribute('aria-colindex') ?? 1) - 1;
    requestGridFocus({rowIndex, colIndex});
    clearScheduledCellFocus();
    focusCell(rowIndex, colIndex);
    openContextMenuAtPoint(
      event.clientX,
      event.clientY,
      gridLabel,
      actions,
      cellElement ?? (event.currentTarget as HTMLElement)
    );
  };

  const toggleSelection = (rowIndex: number) => {
    const item = items[rowIndex];
    if (!item) return;

    if (isCheckboxMode && canCheckItem && !canCheckItem(item) && !localSelectedIds.has(getItemId(item))) return;
    if (onItemToggle) {
      onItemToggle(item, rowIndex);
      return;
    }
    const itemId = getItemId(item);
    const newSelected = new Set(localSelectedIds);
    
    if (newSelected.has(itemId)) {
      newSelected.delete(itemId);
      announce(t('a11y.announce.gridItemDeselected', { count: newSelected.size }));
    } else {
      newSelected.add(itemId);
      announce(t('a11y.announce.gridItemSelected', { count: newSelected.size }));
    }
    
    setLocalSelectedIds(newSelected);
    onSelectionChange?.(newSelected);
  };

  const selectAll = () => {
    const eligible = isCheckboxMode && canCheckItem
      ? items.filter(item => canCheckItem(item) || localSelectedIds.has(getItemId(item)))
      : items;
    if (!eligible.length) return;
    const allIds = new Set(eligible.map(item => getItemId(item)));
    setLocalSelectedIds(allIds);
    onSelectionChange?.(allIds);
    announce(t('a11y.announce.gridAllSelected', { count: allIds.size }));
  };

  const clearSelection = () => {
    setLocalSelectedIds(new Set());
    onSelectionChange?.(new Set());
    announce(t('a11y.announce.gridSelectionCleared'));
  };

  const startEditing = (rowIndex: number, colIndex: number) => {
    const col = columns[colIndex];
    if (col.action || !col.editable) return;

    clearScheduledCellFocus();
    const item = items[rowIndex];
    const value = item[col.key as keyof T];
    editingSessionRef.current = { rowIndex, colIndex, value: String(value || '') };
    setEditingRow(rowIndex);
    setEditingCol(colIndex);
    setEditValue(String(value || ''));
    announce(t('a11y.announce.gridEditing'));
  };

  const saveEdit = () => {
    const session = editingSessionRef.current;
    if (!session) return;

    // Encerra a sessão antes do callback e do foco: desmontar o input pode
    // disparar onBlur sincronamente, que então não pode salvar pela segunda vez.
    editingSessionRef.current = null;
    setEditingRow(-1);
    setEditingCol(-1);
    setEditValue('');
    const validRow = session.rowIndex >= 0 && session.rowIndex < items.length;
    const validColumn = session.colIndex >= 0 && session.colIndex < columns.length;
    if (validRow && validColumn) {
      const item = items[session.rowIndex];
      const column = columns[session.colIndex];
      onCellEdit?.(item, column, session.value, session.rowIndex, session.colIndex);
      announce(t('a11y.announce.gridSaved'));
    }
    gridRef.current?.focus();
  };

  const cancelEdit = () => {
    if (!editingSessionRef.current) return;
    editingSessionRef.current = null;
    setEditingRow(-1);
    setEditingCol(-1);
    setEditValue('');
    announce(t('a11y.announce.gridEditCancelled'));
    gridRef.current?.focus();
  };

  // Handler de foco no container do grid.
  // Quando o grid recebe foco diretamente (tabIndex=0 no container),
  // ativa o foco lazy e move para a primeira célula.
  const handleGridFocus = useCallback((event: React.FocusEvent<HTMLDivElement>) => {
    if (blurFrameRef.current !== null) {
      cancelAnimationFrame(blurFrameRef.current);
      blurFrameRef.current = null;
    }
    gridOwnsFocusRef.current = true;
    // Se o foco veio de dentro do grid (célula → célula), ignora
    if (gridRef.current?.contains(event.relatedTarget as Node)) return;
    // Se já tem uma célula ativa, apenas garantir que o foco vai pra ela
    if (hasReceivedFocusRef.current && focusedRowRef.current >= 0) {
      const cellKey = `${focusedRowRef.current}-${focusedColRef.current}`;
      const cellElement = cellRefs.current.get(cellKey);
      if (cellElement && event.target === gridRef.current) {
        cellElement.focus();
      }
      return;
    }
    // Primeiro foco: ativa o foco lazy
    if (items.length > 0 && columns.length > 0) {
      activateFocus(0, 0);
    }
  }, [items.length, columns.length, activateFocus]);

  const handleGridBlur = useCallback((event: React.FocusEvent<HTMLDivElement>) => {
    const next = event.relatedTarget as Node | null;
    if (next && !gridRef.current?.contains(next)) {
      gridOwnsFocusRef.current = false;
      clearScheduledCellFocus();
      return;
    }
    if (!next) {
      if (blurFrameRef.current !== null) cancelAnimationFrame(blurFrameRef.current);
      blurFrameRef.current = requestAnimationFrame(() => {
        blurFrameRef.current = null;
        if (!gridRef.current?.contains(document.activeElement)) {
          gridOwnsFocusRef.current = false;
          clearScheduledCellFocus();
        }
      });
    }
  }, [clearScheduledCellFocus]);

  const handleKeyDown = (event: React.KeyboardEvent<HTMLDivElement>) => {
    if (rowCount === 0 || columnCount === 0) return;
    // Se o foco lazy não foi ativado, ativa ao pressionar qualquer tecla
    if (focusedRow < 0) {
      activateFocus(0, 0);
      return;
    }

    const keyTarget = event.target as HTMLElement | null;
    if (keyTarget?.closest('.context-menu')) {
      return;
    }

    // Se estamos editando
    if (editingRow >= 0) {
      if (event.key === 'Enter') {
        event.preventDefault();
        saveEdit();
      } else if (event.key === 'Escape') {
        event.preventDefault();
        cancelEdit();
      }
      return;
    }

    let handled = false;
    let newRow = focusedRow;
    let newCol = focusedCol;

    switch (event.key) {
      case ' ':
        event.preventDefault();
        if (isCheckboxMode && columns[focusedCol]?.selectionToggle !== false) {
          toggleSelection(focusedRow);
        } else if (event.ctrlKey && isMultiSelect) {
          toggleSelection(focusedRow);
        } else {
          const col = columns[focusedCol];
          if (col.action || col.keyboardAction) {
            onCellAction?.(items[focusedRow], col, focusedRow, focusedCol);
          }
        }
        return;

      case 'Enter': {
        event.preventDefault();
        const colEnter = columns[focusedCol];
        if (colEnter.key === 'actions' && getRowActions) {
          const cellElement = cellRefs.current.get(`${focusedRow}-${focusedCol}`);
          const rawActions = getRowActions(items[focusedRow], cellElement);
          const actions = rawActions ? normalizeRowActions(rawActions) : rawActions;
          if (actions && actions.length > 0) {
            if (cellElement) {
              openContextMenuForTrigger(cellElement, colEnter.actionLabel || gridLabel, actions);
            }
          }
          return;
        }
        if (colEnter.action || colEnter.keyboardAction) {
          // Se for célula de ação, executa a ação
          onCellAction?.(items[focusedRow], colEnter, focusedRow, focusedCol);
        } else {
          // Se não for ação, ativa o item (abre/edita)
          onActivate?.(items[focusedRow], focusedRow);
        }
        return;
      }

      case 'Delete':
        if (commandManagedActions) return;
        event.preventDefault();
        onDelete?.(items[focusedRow], focusedRow);
        return;

      case 'F2':
        if (commandManagedActions) return;
        event.preventDefault();
        startEditing(focusedRow, focusedCol);
        return;

      case 'Escape':
        // Só consome o Escape quando há seleção a limpar; sem isso ele segue
        // para quem está em volta (ex.: fechar o Modal que hospeda o grid).
        if (isMultiSelect && localSelectedIds.size > 0) {
          event.preventDefault();
          clearSelection();
        }
        return;

      case 'a':
        if (event.ctrlKey && isMultiSelect) {
          event.preventDefault();
          selectAll();
          return;
        }
        break;

      case 'c':
        if (event.ctrlKey && !event.altKey) {
          event.preventDefault();
          // Ctrl+C: copiar célula atual
          // Ctrl+Shift+C: copiar todas as células selecionadas
          if (event.shiftKey && isMultiSelect && localSelectedIds.size > 0) {
            // Copiar todas as linhas selecionadas
            const selectedItems = items.filter(item => localSelectedIds.has(getItemId(item)));
            const textToCopy = selectedItems.map(item => {
              return columns.map(col => {
                const value = item[col.key as keyof T];
                return col.format ? String(col.format(value, item)) : String(value || '');
              }).join('\t');
            }).join('\n');
            navigator.clipboard.writeText(textToCopy);
            announce(t('a11y.announce.gridRowsCopied', { count: selectedItems.length }));
          } else {
            // Copiar apenas a célula focada
            const item = items[focusedRow];
            const col = columns[focusedCol];
            const value = item[col.key as keyof T];
            const textToCopy = col.format ? String(col.format(value, item)) : String(value || '');
            navigator.clipboard.writeText(textToCopy);
            announce(t('a11y.announce.gridCellCopied'));
          }
          return;
        }
        break;

      case 'ArrowUp':
        event.preventDefault();
        if (event.altKey && onMoveItem) {
          if (focusedRow > 0) {
            onMoveItem(focusedRow, focusedRow - 1);
            const movedRow = focusedRow - 1;
            setFocusedRow(movedRow);
            scheduleFocusCell(movedRow, focusedCol);
            announce(t('a11y.announce.gridMovedUp'));
          } else {
            playBumpSound();
          }
          return;
        }
        if (focusedRow === 0) {
          playBumpSound();
          return;
        }
        newRow = Math.max(0, focusedRow - 1);
        handled = true;
        break;

      case 'ArrowDown':
        event.preventDefault();
        if (event.altKey && onMoveItem) {
          if (focusedRow < rowCount - 1) {
            onMoveItem(focusedRow, focusedRow + 1);
            const movedRow = focusedRow + 1;
            setFocusedRow(movedRow);
            scheduleFocusCell(movedRow, focusedCol);
            announce(t('a11y.announce.gridMovedDown'));
          } else {
            playBumpSound();
          }
          return;
        }
        if (focusedRow === rowCount - 1) {
          playBumpSound();
          return;
        }
        newRow = Math.min(rowCount - 1, focusedRow + 1);
        handled = true;
        break;

      case 'ArrowLeft':
        event.preventDefault();
        if (focusedCol === 0) {
          playBumpSound();
          return;
        }
        newCol = Math.max(0, focusedCol - 1);
        handled = true;
        break;

      case 'ArrowRight':
        event.preventDefault();
        if (focusedCol === columnCount - 1) {
          playBumpSound();
          return;
        }
        newCol = Math.min(columnCount - 1, focusedCol + 1);
        handled = true;
        break;

      case 'Home':
        event.preventDefault();
        if (event.ctrlKey) {
          if (focusedRow === 0 && focusedCol === 0) {
            playBumpSound();
            return;
          }
          newRow = 0;
          newCol = 0;
        } else {
          if (focusedCol === 0) {
            playBumpSound();
            return;
          }
          newCol = 0;
        }
        handled = true;
        break;

      case 'End':
        event.preventDefault();
        if (event.ctrlKey) {
          if (focusedRow === rowCount - 1 && focusedCol === columnCount - 1) {
            playBumpSound();
            return;
          }
          newRow = rowCount - 1;
          newCol = columnCount - 1;
        } else {
          if (focusedCol === columnCount - 1) {
            playBumpSound();
            return;
          }
          newCol = columnCount - 1;
        }
        handled = true;
        break;

      case 'PageUp':
        event.preventDefault();
        if (focusedRow === 0) {
          playBumpSound();
          return;
        }
        newRow = Math.max(0, focusedRow - 10);
        handled = true;
        break;

      case 'PageDown':
        event.preventDefault();
        if (focusedRow === rowCount - 1) {
          playBumpSound();
          return;
        }
        newRow = Math.min(rowCount - 1, focusedRow + 10);
        handled = true;
        break;

      case 'ContextMenu':
        if (getRowActions) {
          event.preventDefault();
          const cellElement = cellRefs.current.get(`${focusedRow}-${focusedCol}`);
          const rawActions = getRowActions(items[focusedRow], cellElement);
          const actions = rawActions ? normalizeRowActions(rawActions) : rawActions;
          if (actions && actions.length > 0) {
            if (cellElement) {
              openContextMenuForTrigger(cellElement, gridLabel, actions);
            }
          }
        }
        return;

      case 'F10':
        if (event.shiftKey && getRowActions) {
          event.preventDefault();
          const cellElement = cellRefs.current.get(`${focusedRow}-${focusedCol}`);
          const rawActions = getRowActions(items[focusedRow], cellElement);
          const actions = rawActions ? normalizeRowActions(rawActions) : rawActions;
          if (actions && actions.length > 0) {
            if (cellElement) {
              openContextMenuForTrigger(cellElement, gridLabel, actions);
            }
          }
        }
        return;
    }

    if (handled && (newRow !== focusedRow || newCol !== focusedCol)) {
      const oldRow = focusedRow;
      setFocusedRow(newRow);
      setFocusedCol(newCol);
      focusedRowRef.current = newRow;
      focusedColRef.current = newCol;
      const nextFocusedId = getItemId(items[newRow]);
      if (nextFocusedId !== focusedItemIdRef.current) {
        focusedItemIdRef.current = nextFocusedId;
        onFocusChangeRef.current?.(items[newRow], newRow);
      }

      // Foca a nova célula após atualizar o estado
      scheduleFocusCell(newRow, newCol);

      // Seleção durante navegação — apenas no modo list
      if (!isCheckboxMode && isMultiSelect && newRow !== oldRow) {
        if (event.shiftKey) {
          const start = Math.min(oldRow, newRow);
          const end = Math.max(oldRow, newRow);
          const newSelected = new Set(localSelectedIds);
          for (let i = start; i <= end; i++) {
            newSelected.add(getItemId(items[i]));
          }
          setLocalSelectedIds(newSelected);
          onSelectionChange?.(newSelected);
        } else if (!event.ctrlKey) {
          const itemId = getItemId(items[newRow]);
          const newSelected = new Set([itemId]);
          setLocalSelectedIds(newSelected);
          onSelectionChange?.(newSelected);
        }
      }
    }
  };

  const handleCellClick = (rowIndex: number, colIndex: number, event: React.MouseEvent) => {
    const target = event.target as HTMLElement | null;
    if (target?.closest('.menu-wrapper') || target?.closest('.menu-toggle')) {
      hasReceivedFocusRef.current = true;
      gridOwnsFocusRef.current = true;
      setFocusedRow(rowIndex);
      setFocusedCol(colIndex);
      scheduleFocusCell(rowIndex, colIndex);
      return;
    }
    const col = columns[colIndex];
    
    // Ativa o foco lazy ao clicar (primeiro contato do usuário)
    hasReceivedFocusRef.current = true;
    gridOwnsFocusRef.current = true;
    setFocusedRow(rowIndex);
    setFocusedCol(colIndex);
    
    // Se for célula de ação, executa a ação e para a propagação
    if (col.action) {
      event.preventDefault();
      event.stopPropagation();
      onCellAction?.(items[rowIndex], col, rowIndex, colIndex);
      // Foca a célula clicada após a ação
      scheduleFocusCell(rowIndex, colIndex);
      return;
    }

    // Foca a célula clicada
    scheduleFocusCell(rowIndex, colIndex);

    if (isCheckboxMode && col.selectionToggle !== false) {
      toggleSelection(rowIndex);
    } else if (event.detail === 2) {
      startEditing(rowIndex, colIndex);
    } else if (isMultiSelect && event.ctrlKey) {
      toggleSelection(rowIndex);
    }
  };

  const renderCellContent = (item: T, column: DataGridColumn<T>, rowIndex: number, colIndex: number) => {
    if (editingRow === rowIndex && editingCol === colIndex) {
      return (
        <input
          ref={editInputRef}
          type="text"
          value={editValue}
          onChange={(e) => {
            const value = e.target.value;
            if (editingSessionRef.current) editingSessionRef.current.value = value;
            setEditValue(value);
          }}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.preventDefault();
              saveEdit();
            } else if (e.key === 'Escape') {
              e.preventDefault();
              cancelEdit();
            }
            e.stopPropagation();
          }}
          onBlur={saveEdit}
          className="cell-edit-input"
        />
      );
    }

    const value = item[column.key as keyof T];
    
    if (column.activatesRow?.(item)) {
      return <button type="button" className="action-button" tabIndex={-1} onClick={event => {
        event.stopPropagation();
        requestGridFocus({ rowIndex, colIndex });
        // Commit focus before opening the next surface; a delayed focus would steal it back.
        clearScheduledCellFocus();
        focusCell(rowIndex, colIndex);
        onActivate?.(item, rowIndex);
      }}>{String(value ?? '')}</button>;
    }
    if (column.action) {
      return (
        <button
          type="button"
          className="action-button"
          aria-label={column.actionLabel || column.label}
          tabIndex={-1}  // Não deve ser tabstop - a célula já é focável e recebe Enter/Space
          onClick={(e) => {
            e.stopPropagation();
            e.preventDefault();
            if (column.key === 'actions' && getRowActions) {
              const actions = normalizeRowActions(getRowActions(item, e.currentTarget));
              if (actions.length > 0) {
                openContextMenuForTrigger(e.currentTarget, column.actionLabel || gridLabel, actions);
              }
              return;
            }
            onCellAction?.(item, column, rowIndex, colIndex);
          }}
        >
          <span className="action-icon">{column.actionIcon || '⋮'}</span>
        </button>
      );
    }
    
    if (column.format) {
      return column.format(value, item);
    }
    
    return String(value || '');
  };

  if (rowCount === 0) {
    return (
      <div className="datagrid-empty">
        {t('common.emptyState', 'Nenhum item para exibir')}
      </div>
    );
  }

  const gridAriaRowCount = showHeader ? rowCount + 1 : rowCount;
  const hasRowActions = !!getRowActions && items.some((item) => getRowActions(item).length > 0);
  const enterActivates = !!onActivate || columns.some((column) =>
    (column.key === 'actions' && hasRowActions) ||
    ((column.action || column.keyboardAction) && !!onCellAction),
  );
  const instructions = [
    `${t('ui.dataGrid.descPrefix')} ${rowCount} ${t('ui.dataGrid.descRows')} ${columnCount} ${t('ui.dataGrid.descCols')}`,
    t('ui.dataGrid.hintArrowV'),
    t('ui.dataGrid.hintArrowH'),
    enterActivates ? t('ui.dataGrid.hintEnter') : null,
    isCheckboxMode ? t('ui.dataGrid.hintSpace') : isMultiSelect ? t('ui.dataGrid.hintCtrlSpace') : null,
    hasRowActions ? t('ui.dataGrid.hintContextMenu') : null,
    isMultiSelect ? t('ui.dataGrid.hintCtrlA') : null,
    onMoveItem ? t('ui.dataGrid.hintAltArrow') : null,
    onDelete ? t('ui.dataGrid.hintDelete') : null,
    columns.some((column) => column.editable && !column.action) ? t('ui.dataGrid.hintF2') : null,
    isMultiSelect ? t('ui.dataGrid.hintEscape') : null,
  ].filter((instruction): instruction is string => !!instruction).join(' ');

  const renderRow = (item: T, rowIndex: number, virtualRow?: VirtualItem) => {
    const itemId = getItemId(item);
    const isSelected = localSelectedIds.has(itemId);
    const isFocused = focusedRow >= 0 && rowIndex === focusedRow;

    return (
      <div
        key={itemId}
        data-index={virtualRow?.index}
        ref={virtualRow ? rowVirtualizer.measureElement : undefined}
        style={virtualRow ? { position: 'absolute', top: virtualRow.start, width: '100%' } : undefined}
        className={`datagrid-row ${isSelected ? 'selected' : ''} ${isFocused ? 'focused' : ''}`}
        role="row"
        aria-rowindex={showHeader ? rowIndex + 2 : rowIndex + 1}
        aria-selected={isSelected}
        onContextMenu={getRowActions ? handleRowContextMenu(item, rowIndex) : undefined}
      >
        {columns.map((column, colIndex) => {
          const isCellFocused = focusedRow >= 0 && rowIndex === focusedRow && colIndex === focusedCol;
          const cellKey = `${rowIndex}-${colIndex}`;

          return (
            <div
              key={column.key}
              ref={(el) => {
                if (el) cellRefs.current.set(cellKey, el);
                else cellRefs.current.delete(cellKey);
              }}
              className={`datagrid-cell ${isCellFocused ? 'focused' : ''} ${column.action ? 'action-cell' : ''} ${column.truncate ? 'truncate' : ''}`}
              role="gridcell"
              style={{ width: column.width }}
              aria-colindex={colIndex + 1}
              aria-label={column.cellLabel?.(item) || column.actionLabel || undefined}
              onFocus={(event) => {
                if (event.target === event.currentTarget && !gridRef.current?.contains(event.relatedTarget as Node)
                    && (focusedRowRef.current !== rowIndex || focusedColRef.current !== colIndex)) {
                  activateFocus(rowIndex, colIndex);
                }
              }}
              onClick={(e) => handleCellClick(rowIndex, colIndex, e)}
              tabIndex={isCellFocused ? 0 : -1}
            >
              {renderCellContent(item, column, rowIndex, colIndex)}
            </div>
          );
        })}
      </div>
    );
  };

  const renderRows = () => {
    if (!virtual) return items.map((item, index) => renderRow(item, index));
    const rows = rowVirtualizer.getVirtualItems();
    // Resizing or enabling the virtualizer can yield no measured range for a
    // render. Keep the focused cell mounted until the viewport has been measured.
    if (!rows.length && focusedRow >= 0 && focusedRow < rowCount) return renderRow(items[focusedRow], focusedRow);
    return rows.map(row => renderRow(items[row.index], row.index, row));
  };
  return (
    <>
      <div
        ref={gridRef}
        className={`datagrid-container${isCheckboxMode ? ' datagrid-container--checkbox' : ''}${className ? ` ${className}` : ''}`}
        role="grid"
        aria-label={gridLabel}
        aria-rowcount={gridAriaRowCount}
        aria-colcount={columnCount}
        aria-describedby={instructionsId}
        tabIndex={focusedRow < 0 ? 0 : -1}
        onFocus={handleGridFocus}
        onBlur={handleGridBlur}
        onKeyDown={handleKeyDown}
        onClick={(event) => {
          // Clicks inside cells are handled by handleCellClick. Do not use the
          // focusedRow captured by this render to move focus back to row 0:
          // the cell handler may have just activated a different row in the
          // same bubbling event while lazy focus was still uninitialized.
          if (event.target !== event.currentTarget) return;
          if (items.length > 0 && columns.length > 0) {
            if (focusedRow < 0) {
              activateFocus(0, 0);
            } else {
              focusCell(focusedRow, focusedCol);
            }
          }
        }}
      >
      <div id={instructionsId} className="sr-only">{instructions}</div>
      {showHeader && (
        <div className="datagrid-header" role="row" aria-rowindex={1}>
          {columns.map((column, colIndex) => (
            <div
              key={column.key}
              className="datagrid-header-cell"
              role="columnheader"
              style={{ width: column.width }}
              aria-colindex={colIndex + 1}
              tabIndex={-1}
            >
              {column.label}
            </div>
          ))}
        </div>
      )}
      
      <div ref={bodyRef} className={virtualizeRows ? "datagrid-body datagrid-body--windowed" : "datagrid-body"} onScroll={handleBodyScroll}>
        {virtualizeRows ? <div role="rowgroup" style={virtual ? { position: 'relative', height: rowVirtualizer.getTotalSize() } : undefined}>
          {renderRows()}
        </div> : renderRows()}
          {/* Renderiza o ContextMenu global do grid */}
          <ContextMenu
            items={contextMenu.items}
            x={contextMenu.x}
            y={contextMenu.y}
            visible={contextMenu.visible}
            ariaLabel={contextMenu.ariaLabel}
            onClose={closeContextMenu}
            onSelect={onContextMenuSelectItem}
          />
      </div>
    </div>
    </>
  );
}
