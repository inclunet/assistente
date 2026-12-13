export type ToolTarget =
  | { kind: 'file'; path: string; label: string }
  | { kind: 'url'; url: string; label: string };

export interface ToolPresentation {
  /** Chave i18n; a UI é responsável por localizar a frase. */
  labelKey: string;
  /** Verbo no passado para uma execução concluída com sucesso. */
  completedLabelKey?: string;
  labelValues?: Record<string, string>;
  /** Contexto curto exibido sem transformá-lo necessariamente em link. */
  subjectLabel?: string;
  target?: ToolTarget;
}

type TranslateToolPresentation = (
  key: string,
  values?: Record<string, string>,
) => string;

/** Fonte única do texto curto usado no card e no anúncio acessível. */
export function formatToolPresentation(
  presentation: ToolPresentation,
  translate: TranslateToolPresentation,
  completed = false,
): string {
  const action = translate(completed ? presentation.completedLabelKey ?? presentation.labelKey : presentation.labelKey, presentation.labelValues);
  const subject = presentation.target?.label ?? presentation.subjectLabel;
  return subject ? `${action}: ${subject}` : action;
}

function parseArguments(raw?: string): Record<string, unknown> | undefined {
  if (!raw) return undefined;
  try {
    const parsed: unknown = JSON.parse(raw);
    return parsed && typeof parsed === 'object' && !Array.isArray(parsed)
      ? parsed as Record<string, unknown>
      : undefined;
  } catch {
    return undefined;
  }
}

function textArgument(args: Record<string, unknown> | undefined, ...names: string[]): string | undefined {
  for (const name of names) {
    const value = args?.[name];
    if (typeof value === 'string' && value.trim()) return value.trim();
  }
  return undefined;
}

function fileLabel(path: string): string {
  return path.split(/[\\/]/).filter(Boolean).pop() || path;
}

function urlTarget(value: string): ToolTarget | undefined {
  try {
    const url = new URL(value);
    if (url.protocol !== 'http:' && url.protocol !== 'https:') return undefined;
    return { kind: 'url', url: url.toString(), label: url.hostname };
  } catch {
    return undefined;
  }
}

const nativeActions = new Set([
  'tool_catalog',
  'workspace_list_tabs',
  'workspace_list',
  'workspace_get',
  'workspace_switch',
  'workspace_rename',
  'workspace_create',
  'workspace_delete',
  'workspace_new_tab',
  'workspace_close_tab',
  'list_conversations',
  'delete_conversations',
  'rename_conversation',
  'search_conversations',
  'get_conversation_info',
  'get_messages',
  'read_tool_result',
  'command_catalog',
  'command_config',
  'load_skill',
  'collect_responses',
  'open_deep_link',
  'update_plan',
  'task_list',
  'task',
  'task_note',
  'memory',
  'profile',
  'subagent',
  'job',
  'job_pipeline',
  'mcp_server',
  'plugin',
  'plugin_builder',
  'plugin_repository',
  'send_message',
  'validate_pairing_code',
  'text_edit',
  'move_file',
  'copy_file',
  'delete_file',
  'make_directory',
  'feed_read'
]);

function nativeAction(action: string): ToolPresentation {
  return { labelKey: `chat.nativeTool.${action}.running`, completedLabelKey: `chat.nativeTool.${action}.done` };
}

/**
 * Traduz somente ferramentas nativas que conhecemos. Integrações MCP mantêm
 * uma descrição genérica pelo provedor: não inferimos intenção de schemas ou
 * nomes arbitrários de terceiros (AEP-0107 D3).
 */
export function presentTool(name: string, origin?: string, serverLabel?: string, rawArgs?: string, catalogAction?: string): ToolPresentation {
  if (origin === 'mcp_bridge' || origin === 'mcp_native') {
    return serverLabel?.trim()
      ? { labelKey: 'chat.toolMcpProvider', labelValues: { provider: serverLabel.trim() } }
      : { labelKey: 'chat.toolMcpIntegration' };
  }

  if (origin !== undefined && origin !== 'builtin') {
    return { labelKey: 'chat.toolGeneric', completedLabelKey: 'chat.toolGenericDone' };
  }

  const args = parseArguments(rawArgs);
  if (nativeActions.has(name)) {
    if (name === 'tool_catalog') {
      const action = catalogAction ?? (typeof args?.action === 'string' ? args.action : '');
      switch (action.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, '')) {
        case 'load': return nativeAction('loadTools');
        case 'unload': return nativeAction('unloadTools');
        case 'list_loaded': return nativeAction('listLoaded');
      }
    }
    return nativeAction(name);
  }
  const path = textArgument(args, 'path', 'filePath', 'file');
  const url = textArgument(args, 'url', 'uri', 'href');
  const fileTarget = path ? { kind: 'file' as const, path, label: fileLabel(path) } : undefined;
  const pathLabel = path ? fileLabel(path) : undefined;
  const webTarget = url ? urlTarget(url) : undefined;

  switch (name) {
    case 'read_file': return { labelKey: 'chat.toolReadFile', completedLabelKey: 'chat.toolReadFileDone', target: fileTarget };
    case 'write_file':
    case 'edit_file':
    case 'apply_patch': return { labelKey: 'chat.toolEditFile', completedLabelKey: 'chat.toolEditFileDone', target: fileTarget };
    case 'list_directory': return { labelKey: 'chat.toolListDirectory', completedLabelKey: 'chat.toolListDirectoryDone', subjectLabel: pathLabel };
    case 'search_files':
    case 'grep_search': return { labelKey: 'chat.toolSearchFiles', completedLabelKey: 'chat.toolSearchFilesDone', subjectLabel: pathLabel };
    case 'run_command':
    case 'terminal_session': return { labelKey: 'chat.toolRunCommand', completedLabelKey: 'chat.toolRunCommandDone' };
    case 'web_search':
    case 'search_web': return { labelKey: 'chat.toolSearchWeb', completedLabelKey: 'chat.toolSearchWebDone', target: webTarget };
    case 'web_fetch':
    case 'http_request': return { labelKey: 'chat.toolAccessUrl', completedLabelKey: 'chat.toolAccessUrlDone', target: webTarget };
    default: return { labelKey: 'chat.toolGeneric', completedLabelKey: 'chat.toolGenericDone' };
  }
}
