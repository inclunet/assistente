import { useSyncExternalStore } from 'react';
import { useEditorStore } from '../store/editorStore';

const writers = new Map<string, () => Promise<boolean>>();
const pending = new Set<string>();
const listeners = new Set<() => void>();
const notify = () => listeners.forEach(listener => listener());
const subscribe = (listener: () => void) => {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
};

export function useEditorTabClosing(id: string) {
  return useSyncExternalStore(subscribe, () => pending.has(id));
}

export function registerEditorCloseWriter(id: string, write: () => Promise<boolean>) {
  writers.set(id, write);
  return () => { if (writers.get(id) === write) writers.delete(id); };
}

export async function prepareEditorClose(id: string): Promise<() => void> {
  if (pending.has(id)) throw new Error('Editor close already pending');
  pending.add(id);
  notify();
  const release = () => { pending.delete(id); notify(); };
  try {
    const writer = writers.get(id);
    const doc = useEditorStore.getState().documents[id];
    if (writer ? !await writer() : doc?.isDirty || doc?.hasLocalChanges) {
      throw new Error('Editor changes could not be saved');
    }
    return release;
  } catch (error) {
    release();
    throw error;
  }
}
