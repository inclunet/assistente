import { logger } from '../../utils/logger';
import { useState, useEffect, forwardRef, useImperativeHandle, useLayoutEffect, useCallback, useRef, type ReactNode } from 'react';
import { MessageOutlined, WarningOutlined } from '@ant-design/icons';
import { ComboboxItem } from './Combobox';
import { DecisionDialog } from '../ui/DecisionDialog';
import { Button } from '../ui/Button';
import { BasePicker } from './BasePicker';
import { GetConversationProfiles, GetProfiles, GetActiveProfileSlug, SetActiveProfile } from '@wailsjs/go/wailsapi/Profiles';
import { EventsOn } from '@wailsjs/runtime/runtime';
import { useTranslation } from 'react-i18next';
import { profileDisplayDescription } from '../../lib/profileDescription';

export interface ProfilePickerProps {
  /** Callback when profile is selected */
  onChange?: (slug: string) => boolean | void | Promise<boolean | void>;
  includePluginProfiles?: boolean;
  variant?: 'toolbar' | 'form';
  label?: string;
  description?: string;
  icon?: ReactNode;
  maxWidth?: string;
  onAnnounce?: (message: string) => void;
  shortcut?: string;
  /** Called after a profile is selected. Use to customize focus restoration. */
  onAfterSelect?: () => void;
  /**
   * Controlled value (slug). When set, the picker does NOT change the global
   * active profile — it only calls onChange with the selected slug.
   * Use this for channel/form pickers that need a local selection.
   */
  value?: string;
}

export interface ProfilePickerRef {
  reload: () => Promise<void>;
}

export const ProfilePicker = forwardRef<ProfilePickerRef, ProfilePickerProps>(
  (
    {
      onChange,
      includePluginProfiles = false,
      variant,
      label,
      description,
      icon = <MessageOutlined />,
      maxWidth,
      onAnnounce,
      shortcut,
      onAfterSelect,
      value,
    },
    ref
  ) => {
    const isControlled = value !== undefined;
    const { t } = useTranslation();
    const resolvedLabel = label ?? t('profiles.pickerLabel', 'Perfil');
    const [choice, setChoice] = useState<string | null>(null);
    const [choosingOrigin, setChoosingOrigin] = useState(false);
    const [profileList, setProfileList] = useState<Array<{ name: string; slug: string; description: string; icon: string; source: string; builtin?: boolean; aliases?: string[]; origins?: Array<{slug: string; name: string; skills?: string[]}> }>>([]);
    const [activeSlug, setActiveSlug] = useState<string>('padrao');
    const [loading, setLoading] = useState(true);
    const [error, setError] = useState<string | null>(null);

    const [partial, setPartial] = useState(false);
    useEffect(() => {
      if (partial) onAnnounce?.(t('profiles.pluginCatalogUnavailable'));
    }, [partial, onAnnounce, t]);
    const triggerRef = useRef<HTMLButtonElement>(null);
    const retryRef = useRef<HTMLButtonElement>(null);
    const restoreRetryFocus = useRef(false);
    useLayoutEffect(() => {
      if (loading || !restoreRetryFocus.current) return;
      restoreRetryFocus.current = false;
      if (document.activeElement === document.body) (retryRef.current ?? triggerRef.current)?.focus();
    }, [loading, error, profileList]);

    const requestId = useRef(0);
    const loadProfiles = useCallback(async (background = false) => {
      const request = ++requestId.current;
      if (!background) setLoading(true);
      setError(null);

      try {
        if (isControlled) {
          // Controlled mode: only load profile list, don't read global active
          let partialCatalog = false;
          const allProfiles = await (includePluginProfiles ? GetConversationProfiles().catch(async () => {
            if (request !== requestId.current) return [];
            partialCatalog = true;
            return GetProfiles();
          }) : GetProfiles());
          if (request !== requestId.current) return;
          setPartial(partialCatalog);
          setProfileList(allProfiles || []);
        } else {
          const [allProfiles, currentSlug] = await Promise.all([
            GetProfiles(),
            GetActiveProfileSlug(),
          ]);
          if (request !== requestId.current) return;
          setProfileList(allProfiles || []);
          setPartial(false);
          setActiveSlug(currentSlug || 'padrao');
        }
      } catch (err) {
        if (request !== requestId.current) return;
        setError(err instanceof Error ? err.message : t('profiles.loadError', 'Erro ao carregar perfis'));
        logger.error('[ProfilePicker] Failed to load profiles:', err);
      } finally {
        if (request === requestId.current) setLoading(false);
      }
    }, [includePluginProfiles, isControlled, t]);

    useEffect(() => {
      void loadProfiles();
      return () => { requestId.current += 1; };
    }, [loadProfiles]);

    // Escuta eventos de mudança de perfil (apenas no modo global)
    useEffect(() => {
      if (isControlled) {
        // No controlled mode, still reload list on profile CRUD events
        const unsubCreated = EventsOn('profile:created', () => loadProfiles());
        const unsubDeleted = EventsOn('profile:deleted', () => loadProfiles());
        const unsubUpdated = EventsOn('profile:updated', () => loadProfiles());
        return () => { unsubCreated(); unsubDeleted(); unsubUpdated(); };
      }

      const unsubChanged = EventsOn('profile:changed', (data: { slug: string }) => {
        setActiveSlug(data.slug);
      });
      const unsubCreated = EventsOn('profile:created', () => {
        loadProfiles();
      });
      const unsubDeleted = EventsOn('profile:deleted', () => {
        loadProfiles();
      });
      const unsubUpdated = EventsOn('profile:updated', () => {
        loadProfiles();
      });

      return () => {
        unsubChanged();
        unsubCreated();
        unsubDeleted();
        unsubUpdated();
      };
    }, [loadProfiles, isControlled]);

    useImperativeHandle(ref, () => ({
      reload: loadProfiles,
    }));

    const buildItems = (): ComboboxItem[] => {
      const items: ComboboxItem[] = [];
      // In controlled mode (channel pickers), add option to use global active profile
      if (isControlled) {
        items.push({
          value: '',
          label: t('profiles.useActiveGlobal'),
        });
      }
      const localNames = new Set(profileList.filter(profile => profile.source !== 'plugin').map(profile => profile.name));
      const pluginNames = new Set(profileList.filter(profile => profile.source === 'plugin').map(profile => profile.name));
      for (const profile of profileList) {
        const displayDescription = profileDisplayDescription(t, profile);
        items.push({
          value: profile.slug,
          label: localNames.has(profile.name) && pluginNames.has(profile.name)
            ? t(profile.source === 'plugin' ? 'profiles.pluginProfileLabel' : 'profiles.localProfileLabel', {name:profile.name})
            : profile.name.trim(),
          sublabel: displayDescription || undefined,
        });
      }
      return items;
    };

    const selectControlledProfile = async (slug: string, name: string) => {
      if (await onChange?.(slug) !== false) {
        onAnnounce?.(t('profiles.selectedAnnounce', 'Perfil selecionado: {{name}}', { name }));
      }
    };

    const handleSelect = async (newValue: string) => {
      if (isControlled) {
        // Controlled mode: just call onChange, don't set global profile
        const profile = profileList.find(p => p.slug === newValue);
        if (profile?.origins?.length) {
          setChoice(newValue);
          setChoosingOrigin(true);
          return;
        }
        // Pin an automatic choice too. Later changes to other installations must
        // not change which permission was used for this selection.
        await selectControlledProfile(profile?.source === 'plugin' && profile.aliases?.length ? profile.aliases[0] : newValue, profile?.name || newValue || t('profiles.useActiveGlobal'));
        return;
      }

      try {
        await SetActiveProfile(newValue);
        setActiveSlug(newValue);
        const profile = profileList.find(p => p.slug === newValue);
        onAnnounce?.(t('profiles.changedAnnounce', 'Perfil alterado para {{name}}', { name: profile?.name || newValue }));
        onChange?.(newValue);
      } catch (err) {
        logger.error('[ProfilePicker] Error setting profile:', err);
      }
    };

    // Effective selected value
    const currentGroup = profileList.find(profile => value && (profile.aliases?.includes(value) || profile.origins?.some(origin => origin.slug === value)));
    const selectedSlug = isControlled ? (currentGroup?.slug ?? value ?? '') : activeSlug;
    const choiceProfile = profileList.find(profile => profile.slug === choice);
    const origins = choiceProfile?.origins ?? [];
    useEffect(() => {
      if (origins.length === 0) setChoosingOrigin(false);
    }, [origins.length]);
    const loadingLabel = t('profiles.loading', 'Carregando perfis...');

    const loadingState = (
      <div className="voice-picker voice-picker--loading">
        <span className="voice-picker__icon" aria-hidden="true">{icon}</span>
        <span className="voice-picker__loading">{loadingLabel}</span>
      </div>
    );

    const errorState = (
      <div className="voice-picker voice-picker--error">
        <span className="voice-picker__icon"><WarningOutlined aria-hidden="true" /></span>
        <span className="voice-picker__error">{error}</span>
        <Button ref={retryRef} onClick={event => {
          restoreRetryFocus.current = document.activeElement === event.currentTarget;
          void loadProfiles();
        }}>{t('pickers.base.retry', 'Tentar novamente')}</Button>
      </div>
    );

    const emptyState = (
      <div className="voice-picker voice-picker--empty">
        <span className="voice-picker__icon" aria-hidden="true">{icon}</span>
        <span>{t('profiles.empty', 'Nenhum perfil')}</span>
      </div>
    );

    return (
      <>
      {partial && !error && <span>{t('profiles.pluginCatalogUnavailable')}</span>}
      <BasePicker
        variant={variant ?? 'form'}
        items={buildItems()}
        onOpen={includePluginProfiles ? () => void loadProfiles(true) : undefined}
        triggerRef={triggerRef}
        selected={selectedSlug}
        onSelect={handleSelect}
        label={resolvedLabel}
        description={description}
        icon={icon}
        maxWidth={maxWidth}
        onAnnounce={onAnnounce}
        shortcut={shortcut}
        loading={loading}
        loadingLabel={loadingLabel}
        error={error}
        loadingState={loadingState}
        errorState={errorState}
        emptyState={emptyState}
        showFormLabel={false}
        wrapCombobox
        comboboxWrapperClassName="voice-picker"
        comboboxWrapperProps={{ 'data-picker': 'profile' } as React.HTMLAttributes<HTMLDivElement>}
        onAfterSelect={onAfterSelect}
      />
      {choiceProfile && origins.length > 0 && <DecisionDialog
        isOpen={choosingOrigin}
        title={t('profiles.choosePluginOrigin', { name: choiceProfile.name })}
        description={t('profiles.choosePluginOriginHelp')}
        body={<ul>{origins.map(origin => <li key={origin.slug}>{origin.name}{origin.skills?.length ? ' · ' + origin.skills.join(', ') : ''}</li>)}</ul>}
        actions={[{ id: origins[0].slug, label: origins[0].name }, ...origins.slice(1).map(origin => ({ id: origin.slug, label: origin.name }))]}
        onCancel={() => setChoosingOrigin(false)}
        onAction={id => {
          setChoosingOrigin(false);
          if (!origins.some(origin => origin.slug === id)) return;
          void selectControlledProfile(id, choiceProfile.name);
        }}
      />}
      </>
    );
  }
);

ProfilePicker.displayName = 'ProfilePicker';
