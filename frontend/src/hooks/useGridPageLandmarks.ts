import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { useLandmarkNavigation, useHasParentLandmarks, type Landmark } from './useLandmarkNavigation';

export interface UseGridPageLandmarksOptions {
  /** CSS class of the page root, used to scope queries (e.g. 'history-page') */
  pageClass: string;
  /** Extra landmarks inserted after toolbar and before the grid. */
  extraLandmarks?: Landmark[];
  /** Primary content target when the active panel contains a form instead of a grid. */
  contentLandmark?: Landmark;
}

/**
 * Ready-made F6 landmark navigation for the standard Toolbar + DataGrid pages.
 *
 * Zones: toolbar → (extra) → grid.
 */
export function useGridPageLandmarks({ pageClass, extraLandmarks, contentLandmark }: UseGridPageLandmarksOptions) {
  const { t } = useTranslation();
  const parentOwns = useHasParentLandmarks();

  const landmarks = useMemo<Landmark[]>(() => {
    const scope = () => document.querySelector(`.${pageClass}`) as HTMLElement | null;

    const base: Landmark[] = [
      {
        id: 'topbar',
        label: t('landmarks.topbar'),
        focus: () => {
          const topbar = document.querySelector('.topbar') as Element | null;
          if (!topbar) return false;
          const btn = topbar.querySelector('button:not([disabled])') as HTMLButtonElement | null;
          if (!btn) return false;
          btn.focus();
          return true;
        },
        contains: () => !!document.activeElement?.closest?.('.topbar'),
      },
      {
        id: 'toolbar',
        label: t('landmarks.toolbar'),
        focus: () => {
          const page = scope();
          if (!page) return false;
          const toolbar = page.querySelector('[role="toolbar"]') as Element | null;
          if (!toolbar) return false;
          const control = toolbar.querySelector<HTMLElement>('[data-landmark-entry]:not(:disabled)')
            ?? toolbar.querySelector<HTMLElement>('button:not([disabled])')
            ?? toolbar.querySelector<HTMLInputElement>('input:not([disabled])');
          if (!control) return false;
          control.focus();
          return true;
        },
        contains: () => !!document.activeElement?.closest?.(`${`.${pageClass}`} [role="toolbar"]`),
      },
    ];

    if (extraLandmarks) {
      base.push(...extraLandmarks);
    }

    base.push(contentLandmark ?? {
      id: 'grid',
      label: t('landmarks.grid'),
      focus: () => {
        const page = scope();
        if (!page) return false;
        const cell = page.querySelector<HTMLElement>('.datagrid-container [role="gridcell"][tabindex="0"]')
          ?? page.querySelector<HTMLElement>('.datagrid-container [role="gridcell"]');
        if (cell) { cell.focus(); return true; }
        const grid = page.querySelector('[role="grid"]') as HTMLElement | null;
        if (grid) { grid.focus(); return true; }
        const toolbar = page.querySelector('[role="toolbar"]') as Element | null;
        const control = toolbar?.querySelector('button:not([disabled]), input:not([disabled])') as HTMLElement | null;
        if (control) { control.focus(); return true; }
        return false;
      },
      contains: () => !!document.activeElement?.closest?.('.datagrid-container'),
    });

    return base;
  }, [pageClass, extraLandmarks, contentLandmark, t]);

  useLandmarkNavigation({ landmarks, defaultLandmarkId: contentLandmark?.id ?? 'grid', enabled: !parentOwns });
}
