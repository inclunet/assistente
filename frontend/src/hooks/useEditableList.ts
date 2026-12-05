import { logger } from '../utils/logger';
import { useState, useCallback } from 'react';
import { useTranslation } from 'react-i18next';
import { useAnnouncer } from './useAnnouncer';
import { useConfirm } from './useConfirm';
import { useUIStore } from '../store/uiStore';

export interface EditableItem {
  id: string | number;
  [key: string]: unknown;
}

export interface EditableListOperations<T extends EditableItem, TCreate = T, TUpdate = T> {
  /**
   * Função para buscar lista de itens do backend
   */
  loadItems: () => Promise<T[]>;
  /**
   * Função para buscar item específico por ID (opcional, se null usa item da lista)
   */
  loadItem?: (id: string | number) => Promise<T>;
  /**
   * Função para criar novo item
   */
  createItem?: (data: TCreate) => Promise<string | number>;
  /**
   * Função para atualizar item existente
   */
  updateItem?: (id: string | number, data: TUpdate) => Promise<void>;
  /**
   * Função para deletar item
   */
  deleteItem?: (id: string | number) => Promise<void>;
}

export interface EditableListMessages<T extends EditableItem = EditableItem> {
  loadError?: string;
  createSuccess?: string;
  createError?: string;
  updateSuccess?: string;
  updateError?: string;
  deleteSuccess?: string;
  deleteError?: string;
  deleteConfirm?: string | ((item: T) => string);
}

export interface EditableListOptions<T extends EditableItem> {
  getOperationSignal?: () => AbortSignal;
  /**
   * Nome da entidade para mensagens padrão
   */
  entityName: string;
  /**
   * Mensagens customizadas (opcional)
   */
  messages?: EditableListMessages<T>;
  /**
   * Callback de validação antes de salvar (retorna mensagem de erro ou null)
   */
  validate?: (item: T, isNew: boolean) => string | null;
  /**
   * Função para criar item default para novo registro
   */
  createDefault: () => T;
  /**
   * Callback após criar/atualizar com sucesso
   */
  onSuccess?: () => void;
  /**
   * Callback após deletar com sucesso
   */
  onDeleteSuccess?: () => void;
  /**
   * Verifica se o item pode ser deletado (ex: não deletar item ativo).
   * Pode ser assíncrono (ex.: diálogo de confirmação acessível).
   */
  canDelete?: (item: T) => boolean | string | Promise<boolean | string>;
  /**
   * Quando true, não chama o DecisionDialog após canDelete (ex.: confirmação já feita em canDelete).
   */
  skipBuiltInDeleteConfirm?: boolean;
}

export interface UseEditableListResult<T extends EditableItem> {
  // Estado da lista
  items: T[];
  loading: boolean;
  loadItems: () => Promise<void>;

  // Estado do editor
  editingItem: T | null;
  editingId: string | number | null;
  isNew: boolean;
  saving: boolean;

  // Ações do editor
  openNew: () => void;
  openEdit: (item: T) => Promise<void>;
  closeEditor: () => void;
  updateField: <K extends keyof T>(field: K, value: T[K]) => void;
  setEditingItem: (item: T | null) => void;
  save: () => Promise<void>;

  // Ações de item
  deleteItem: (item: T) => Promise<void>;
}

export function useEditableList<T extends EditableItem, TCreate = T, TUpdate = T>(
  operations: EditableListOperations<T, TCreate, TUpdate>,
  options: EditableListOptions<T>
): UseEditableListResult<T> {
  const addToast = useUIStore((s) => s.addToast);
  const { announce } = useAnnouncer();
  const { t } = useTranslation();
  const confirm = useConfirm();

  // Estado da lista
  const [items, setItems] = useState<T[]>([]);
  const [loading, setLoading] = useState(false);

  // Estado do editor
  const [editingItem, setEditingItem] = useState<T | null>(null);
  const [editingId, setEditingId] = useState<string | number | null>(null);
  const [isNew, setIsNew] = useState(false);
  const [saving, setSaving] = useState(false);

  const messages = options.messages || {};
  const getErrorMessage = (error: unknown) =>
    error instanceof Error ? error.message : String(error ?? '');

  // --- Lista ---

  const loadItems = useCallback(async () => {
    const signal = options.getOperationSignal?.();
    if (signal?.aborted) return;
    setLoading(true);
    try {
      const list = await operations.loadItems();
      if (!signal?.aborted) setItems(list);
    } catch (error) {
      if (signal?.aborted) return;
      logger.error(`Erro ao carregar ${options.entityName}:`, error);
      addToast(
        messages.loadError || t('editableList.loadError', { name: options.entityName }),
        'error'
      );
    } finally {
      setLoading(false);
    }
  }, [operations, options.getOperationSignal, options.entityName, messages.loadError, addToast, t]);

  // --- Editor ---

  const openNew = useCallback(() => {
    const defaultItem = options.createDefault();
    setEditingItem(defaultItem);
    setEditingId(null);
    setIsNew(true);
    announce(t('a11y.announce.editorOpenedNew', { name: options.entityName }));
  }, [options, announce, t]);

  const openEdit = useCallback(async (item: T) => {
    const signal = options.getOperationSignal?.();
    if (signal?.aborted) return;
    try {
      // Se há função para carregar item completo, usa ela
      const fullItem = operations.loadItem
        ? await operations.loadItem(item.id)
        : item;

      if (signal?.aborted) return;
      setEditingItem(fullItem);
      setEditingId(item.id);
      setIsNew(false);
      announce(t('a11y.announce.editorOpened', { name: getName(item) }));
    } catch (error) {
      if (signal?.aborted) return;
      logger.error(`Erro ao carregar ${options.entityName}:`, error);
      addToast(
        messages.loadError || t('editableList.loadError', { name: options.entityName }),
        'error'
      );
    }
  }, [operations, options.getOperationSignal, options.entityName, messages.loadError, addToast, announce, t]);

  const closeEditor = useCallback(() => {
    setEditingItem(null);
    setEditingId(null);
    setIsNew(false);
    announce(t('a11y.announce.editorClosed'));
  }, [announce, t]);

  const updateField = useCallback(<K extends keyof T>(field: K, value: T[K]) => {
    setEditingItem(prev => {
      if (!prev) return null;
      return { ...prev, [field]: value };
    });
  }, []);

  const save = useCallback(async () => {
    const signal = options.getOperationSignal?.();
    if (!editingItem || signal?.aborted) return;

    // Validação
    if (options.validate) {
      const error = options.validate(editingItem, isNew);
      if (error) {
        addToast(error, 'error');
        return;
      }
    }

    const missingOperationMessage = isNew
      ? messages.createError || t('editableList.createError', { name: options.entityName })
      : messages.updateError || t('editableList.updateError', { name: options.entityName });
    if ((isNew && !operations.createItem) || (!isNew && !operations.updateItem)) {
      addToast(missingOperationMessage, 'error');
      return;
    }

    setSaving(true);
    try {
      if (isNew) {
        const newId = await operations.createItem!(editingItem as unknown as TCreate);
        if (signal?.aborted) return;
        addToast(
          messages.createSuccess || t('editableList.createSuccess', { name: options.entityName }),
          'success',
          undefined,
          undefined,
          { suppressAnnounce: true },
        );
        announce(t('a11y.announce.itemCreated', { name: getName(editingItem) }));
        setIsNew(false);
        setEditingId(newId);
      } else if (editingId !== null) {
        await operations.updateItem!(editingId, editingItem as unknown as TUpdate);
        if (signal?.aborted) return;
        addToast(
          messages.updateSuccess || t('editableList.updateSuccess', { name: options.entityName }),
          'success',
          undefined,
          undefined,
          { suppressAnnounce: true },
        );
        announce(t('a11y.announce.itemUpdated', { name: getName(editingItem) }));
      }

      await loadItems();
      if (signal?.aborted) return;
      closeEditor();
      options.onSuccess?.();
    } catch (error: unknown) {
      if (signal?.aborted) return;
      logger.error(`Erro ao salvar ${options.entityName}:`, error);
      const errorMessage = isNew
        ? messages.createError || t('editableList.createError', { name: options.entityName })
        : messages.updateError || t('editableList.updateError', { name: options.entityName });
      addToast(getErrorMessage(error) || errorMessage, 'error');
    } finally {
      setSaving(false);
    }
  }, [
    editingItem,
    editingId,
    isNew,
    operations,
    options,
    messages,
    addToast,
    announce,
    t,
    loadItems,
    closeEditor,
  ]);

  const deleteItem = useCallback(async (item: T) => {
    if (!operations.deleteItem) {
      addToast(messages.deleteError || t('editableList.deleteError', { name: options.entityName }), 'error');
      return;
    }

    const signal = options.getOperationSignal?.();
    if (signal?.aborted) return;
    // Verifica se pode deletar
    if (options.canDelete) {
      const canDelete = await Promise.resolve(options.canDelete(item));
      if (typeof canDelete === 'string') {
        addToast(canDelete, 'error');
        return;
      }
      if (!canDelete) {
        addToast(t('editableList.cannotDelete', { name: options.entityName }), 'error');
        return;
      }
    }

    // Confirmação acessível via DecisionDialog (omitida quando a página usa
    // confirmação própria, ex. useConfirm em canDelete).
    if (!options.skipBuiltInDeleteConfirm) {
      const confirmMessage =
        typeof messages.deleteConfirm === 'function'
          ? messages.deleteConfirm(item)
          : messages.deleteConfirm || t('editableList.deleteConfirm', {
              name: getName(item),
              defaultValue: `Tem certeza que deseja excluir "${getName(item)}"?`,
            });
      const ok = await confirm({
        signal,
        title: t('editableList.deleteConfirmTitle', {
          name: options.entityName,
          defaultValue: `Excluir ${options.entityName}`,
        }),
        message: confirmMessage,
        confirmText: t('common.delete', 'Excluir'),
        cancelText: t('common.cancel', 'Cancelar'),
        variant: 'danger',
      });
      if (!ok) return;
    }

    try {
      if (signal?.aborted) return;
      await operations.deleteItem(item.id);
      if (signal?.aborted) return;
      addToast(
        messages.deleteSuccess || t('editableList.deleteSuccess', { name: options.entityName }),
        'success',
        undefined,
        undefined,
        { suppressAnnounce: true },
      );
      announce(t('a11y.announce.itemDeleted', { name: options.entityName }));

      // Fecha editor se estava editando este item
      if (editingId === item.id) {
        closeEditor();
      }

      await loadItems();
      if (!signal?.aborted) options.onDeleteSuccess?.();
    } catch (error: unknown) {
      if (signal?.aborted) return;
      logger.error(`Erro ao excluir ${options.entityName}:`, error);
      addToast(
        getErrorMessage(error) || messages.deleteError || t('editableList.deleteError', { name: options.entityName }),
        'error'
      );
    }
  }, [operations, options, messages, addToast, announce, t, confirm, editingId, closeEditor, loadItems]);

  return {
    // Lista
    items,
    loading,
    loadItems,

    // Editor
    editingItem,
    editingId,
    isNew,
    saving,

    // Ações
    openNew,
    openEdit,
    closeEditor,
    updateField,
    setEditingItem,
    save,
    deleteItem,
  };
}

// Helper para obter nome do item
function getName(item: EditableItem): string {
  const name = item.name;
  if (typeof name === 'string' && name.trim()) return name;

  const title = item.title;
  if (typeof title === 'string' && title.trim()) return title;

  const slug = item.slug;
  if (typeof slug === 'string' && slug.trim()) return slug;

  const id = item.id;
  return typeof id === 'string' || typeof id === 'number' ? String(id) : 'Item';
}
