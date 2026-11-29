import type { ReactNode } from 'react';
import { CollapsibleSection } from '../ui/CollapsibleSection';
import { DataGrid, type DataGridColumn, type DataGridProps } from '../ui/DataGrid';
import { useToolbarKeyboardNav } from '../../hooks/useToolbarKeyboardNav';

export function resourceSelectionColumn<T>(
  header: string,
  isChecked: (row: T) => boolean,
  accessibleName: (row: T) => string,
  isDisabled?: (row: T) => boolean,
): DataGridColumn<T> {
  return {
    key: 'checked', label: header, width: '40px', cellLabel: accessibleName,
    format: (_, row) => (
      <input type="checkbox" checked={isChecked(row)} disabled={isDisabled?.(row)} readOnly tabIndex={-1}
        aria-label={accessibleName(row)} style={{ pointerEvents: 'none' }} />
    ),
  };
}

export interface ResourceSelectionSectionProps<TRow> {
  title: string;
  isOpen: boolean;
  onToggle: () => void;
  disabled?: boolean;
  badge: 'on' | 'off';
  hasItems: boolean;
  hint: string;
  searchValue: string;
  onSearchChange: (value: string) => void;
  searchPlaceholder: string;
  searchLabel: string;
  searchTestId?: string;
  toolbarLabel: string;
  toolbarTestId?: string;
  filterNode?: ReactNode;
  showSelectAll: boolean;
  showDeselectAll: boolean;
  onSelectFiltered: () => void;
  onDeselectFiltered: () => void;
  selectAllLabel: string;
  deselectAllLabel: string;
  selectAllTestId?: string;
  deselectAllTestId?: string;
  extraToolbarActions?: ReactNode;
  rows: TRow[];
  columns: DataGridColumn<TRow>[];
  gridLabel: string;
  getItemId: (item: TRow) => string | number;
  selectedIds: Set<string | number>;
  onSelectionChange: (selectedIds: Set<string | number>) => void;
  onMoveItem?: (fromIndex: number, toIndex: number) => void;
  onFocusChange?: (item: TRow | null) => void;
  onItemToggle?: (item: TRow, rowIndex: number) => void;
  gridClassName?: string;
  canCheckItem?: DataGridProps<TRow>['canCheckItem'];
  getRowActions?: DataGridProps<TRow>['getRowActions'];
  noResultsMessage: string;
  emptyMessage: string;
  children?: ReactNode;
}

export function ResourceSelectionSection<TRow>({
  title,
  isOpen,
  onToggle,
  badge,
  ...content
}: ResourceSelectionSectionProps<TRow>) {
  return (
    <CollapsibleSection
      title={title}
      isOpen={isOpen}
      onToggle={onToggle}
      disabled={content.disabled}
      badge={badge}
    >
      <ResourceSelectionContent {...content} />
    </CollapsibleSection>
  );
}

export function ResourceSelectionContent<TRow>({
  disabled = false,
  getRowActions,
  hasItems,
  hint,
  searchValue,
  onSearchChange,
  searchPlaceholder,
  searchLabel,
  searchTestId,
  toolbarLabel,
  toolbarTestId,
  filterNode,
  showSelectAll,
  showDeselectAll,
  onSelectFiltered,
  onDeselectFiltered,
  selectAllLabel,
  deselectAllLabel,
  selectAllTestId,
  deselectAllTestId,
  extraToolbarActions,
  rows,
  columns,
  gridLabel,
  getItemId,
  selectedIds,
  onSelectionChange,
  onMoveItem,
  onFocusChange,
  canCheckItem,
  onItemToggle,
  gridClassName,
  noResultsMessage,
  emptyMessage,
  children,
}: Omit<ResourceSelectionSectionProps<TRow>, 'title' | 'isOpen' | 'onToggle' | 'badge'>) {
  const toolbarRef = useToolbarKeyboardNav();

  return (
    <>
      {hasItems ? (
        <>
          {hint && <p className="profiles-field__hint">{hint}</p>}
          <input
            type="text"
            className="profiles-field__filter-search"
            placeholder={searchPlaceholder}
            value={searchValue}
            onChange={(e) => onSearchChange(e.target.value)}
            aria-label={searchLabel}
            data-testid={searchTestId}
          />
          <div
            ref={toolbarRef}
            className="profiles-field__tools-actions"
            role="toolbar"
            aria-label={toolbarLabel}
            data-testid={toolbarTestId}
          >
            {filterNode}
            {showSelectAll && (
              <button
                type="button"
                className="profiles-field__tools-toggle"
                onClick={onSelectFiltered}
                disabled={disabled}
                data-testid={selectAllTestId}
              >
                {selectAllLabel}
              </button>
            )}
            {showDeselectAll && (
              <button
                type="button"
                className="profiles-field__tools-toggle"
                onClick={onDeselectFiltered}
                disabled={disabled}
                data-testid={deselectAllTestId}
              >
                {deselectAllLabel}
              </button>
            )}
            {extraToolbarActions}
          </div>
          {rows.length > 0 ? (
            <DataGrid<TRow>
              getRowActions={getRowActions}
              items={rows}
              columns={columns}
              label={gridLabel}
              getItemId={getItemId}
              selectedIds={selectedIds}
              selectionMode="checkbox"
              onSelectionChange={onSelectionChange}
              onMoveItem={onMoveItem}
              onFocusChange={onFocusChange}
              canCheckItem={canCheckItem}
              onItemToggle={onItemToggle}
              showHeader={true}
              autoFocusOnMount={false}
              className={gridClassName}
            />
          ) : (
            <p className="profiles-field__hint profiles-field__no-results">{noResultsMessage}</p>
          )}
          {children}
        </>
      ) : (
        <p className="profiles-field__hint profiles-field__empty">{emptyMessage}</p>
      )}
    </>
  );
}
