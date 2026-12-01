import { ConfirmDialog } from './ConfirmDialog';
import { useConfirmStore } from '../../store/confirmStore';

export function ConfirmHost() {
  const active = useConfirmStore((s) => s.active);
  const confirm = useConfirmStore((s) => s.confirm);
  const cancel = useConfirmStore((s) => s.cancel);

  return (
    <ConfirmDialog
      key={active?.id}
      isOpen={!!active}
      title={active?.title ?? ''}
      message={active?.message ?? ''}
      readingRegions={active?.readingRegions}
      confirmText={active?.confirmText}
      cancelText={active?.cancelText}
      variant={active?.variant}
      onConfirm={confirm}
      onCancel={cancel}
      // confirmStore restaura o elemento que abriu o pedido.
      returnFocusOnClose={false}
    />
  );
}
