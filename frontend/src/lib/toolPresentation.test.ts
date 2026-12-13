import { describe, expect, it } from 'vitest';
import { formatToolPresentation, presentTool } from './toolPresentation';

import ptBR from '../locales/pt-BR';
import en from '../locales/en';
import es from '../locales/es';

describe('presentTool', () => {
  it('localiza as operações nativas e as ações do catálogo nos três idiomas', () => {
    const variants: Record<string, string> = { loadTools: 'load', unloadTools: 'unload', listLoaded: 'list_loaded' };
    for (const [key, labels] of Object.entries(ptBR.translation.chat.nativeTool)) {
      const action = variants[key];
      const args = JSON.stringify({ action, query: 'segredo', ids: ['privado'] });
      const result = presentTool(action ? 'tool_catalog' : key, 'builtin', undefined, args);
      expect(result).toEqual({ labelKey: `chat.nativeTool.${key}.running`, completedLabelKey: `chat.nativeTool.${key}.done` });
      for (const locale of [en, es, ptBR]) {
        const entries = locale.translation.chat.nativeTool;
        const entry = entries[key as keyof typeof entries];
        expect(entry.running.trim()).toBeTruthy();
        expect(entry.done.trim()).toBeTruthy();
      }
      expect(labels.running).not.toBe(labels.done);
    }
  });

  it.each(['plugin', 'plugin_builder', 'plugin_repository'])('identifica %s pelo nome apenas na origem nativa', (name) => {
    expect(presentTool(name, 'builtin')).toEqual({
      labelKey: `chat.nativeTool.${name}.running`, completedLabelKey: `chat.nativeTool.${name}.done`,
    });
    expect(presentTool(name, 'mcp_native')).toEqual({ labelKey: 'chat.toolMcpIntegration' });
  });

  it('descreve o pedido concluído mesmo quando o catálogo recusa todos os itens', () => {
    // O catálogo pode responder com sucesso e count=0. O card recebe apenas a prévia da entrada.
    expect(ptBR.translation.chat.nativeTool.loadTools.done).toBe('Solicitou o carregamento de ferramentas');
    expect(ptBR.translation.chat.nativeTool.unloadTools.done).toBe('Solicitou a remoção de ferramentas da sessão');
  });

  it('mantém o catálogo identificável com prévia incompleta e respeita a origem da chamada', () => {
    expect(presentTool('tool_catalog', 'builtin', undefined, '{"action":')).toEqual({
      labelKey: 'chat.nativeTool.tool_catalog.running', completedLabelKey: 'chat.nativeTool.tool_catalog.done',
    });
    expect(presentTool('tool_catalog', 'builtin', undefined, '{"bytes":74,"fields":["tool_call"]}', 'load')).toEqual({
      labelKey: 'chat.nativeTool.loadTools.running', completedLabelKey: 'chat.nativeTool.loadTools.done',
    });
    expect(presentTool('tool_catalog', 'builtin', undefined, JSON.stringify({ action: '\u0085load\n' })).labelKey)
      .toBe('chat.nativeTool.loadTools.running');
    expect(presentTool('workspace_new_tab', 'mcp_bridge', 'Exemplo').labelKey).toBe('chat.toolMcpProvider');
    expect(presentTool('delete_conversations', 'acp_agent').labelKey).toBe('chat.toolGeneric');
  });

  it('apresenta uma ferramenta nativa de arquivo sem expor o caminho inteiro', () => {
    const presentation = presentTool('edit_file', 'builtin', undefined, '{"path":"C:\\\\projetos\\\\demo\\\\arquivo.txt"}');

    expect(presentation.labelKey).toBe('chat.toolEditFile');
    expect(presentation.completedLabelKey).toBe('chat.toolEditFileDone');
    expect(presentation.target).toEqual({ kind: 'file', path: 'C:\\projetos\\demo\\arquivo.txt', label: 'arquivo.txt' });
  });

  it('mantém MCP no fallback por provedor, sem inferir o nome da ferramenta', () => {
    const presentation = presentTool('crm_consultar_cliente', 'mcp_native', 'CRM Exemplo', '{"cliente":"Ana"}');

    expect(presentation).toEqual({ labelKey: 'chat.toolMcpProvider', labelValues: { provider: 'CRM Exemplo' } });
  });

  it('não expõe o termo técnico MCP quando o provedor não tem nome público', () => {
    expect(presentTool('crm_consultar_cliente', 'mcp_native')).toEqual({ labelKey: 'chat.toolMcpIntegration' });
  });

  it('aceita somente URLs http(s) como alvo acionável', () => {
    expect(presentTool('web_fetch', 'builtin', undefined, '{"url":"https://docs.exemplo.com/guia"}').target)
      .toEqual({ kind: 'url', url: 'https://docs.exemplo.com/guia', label: 'docs.exemplo.com' });
    expect(presentTool('web_fetch', 'builtin', undefined, '{"url":"file:///segredo"}').target).toBeUndefined();
  });

  it('não transforma escopos de busca e listagem em links de arquivo', () => {
    const args = '{"path":"C:\\\\repo\\\\src"}';
    const search = presentTool('search_files', 'builtin', undefined, args);
    const listing = presentTool('list_directory', 'builtin', undefined, args);

    expect(search).toMatchObject({ subjectLabel: 'src' });
    expect(listing).toMatchObject({ subjectLabel: 'src' });
    expect(search.target).toBeUndefined();
    expect(listing.target).toBeUndefined();
    expect(formatToolPresentation(search, (key) => key)).toBe('chat.toolSearchFiles: src');
  });

  it('apresenta comandos nativos sem expor o comando executado', () => {
    expect(presentTool('run_command', 'builtin', undefined, '{"command":"echo segredo"}')).toEqual({
      labelKey: 'chat.toolRunCommand',
      completedLabelKey: 'chat.toolRunCommandDone',
    });
    expect(presentTool('terminal_session', 'builtin')).toEqual({ labelKey: 'chat.toolRunCommand', completedLabelKey: 'chat.toolRunCommandDone' });
  });

  it('formata a mesma frase amigável usada pelo card e pelo leitor de telas', () => {
    const presentation = presentTool('read_file', 'builtin', undefined, '{"path":"C:\\\\repo\\\\segredo\\\\arquivo.txt"}');
    const translated = formatToolPresentation(presentation, (key) => key === 'chat.toolReadFile' ? 'Lendo arquivo' : key);

    expect(translated).toBe('Lendo arquivo: arquivo.txt');
    expect(translated).not.toContain('C:\\repo');
  });

  it('não expõe o nome técnico de uma ferramenta desconhecida', () => {
    const presentation = presentTool('crm_internal_lookup_v2', 'builtin');

    expect(presentation).toEqual({ labelKey: 'chat.toolGeneric', completedLabelKey: 'chat.toolGenericDone' });
    expect(formatToolPresentation(presentation, () => 'Executando ferramenta')).toBe('Executando ferramenta');
  });

  it('usa o verbo concluído sem mudar o destino nem inferir sucesso de falhas', () => {
    const presentation = presentTool('read_file', 'builtin', undefined, '{"path":"C:/repo/arquivo.txt"}');
    const translate = (key: string) => ({ 'chat.toolReadFile': 'Lendo arquivo', 'chat.toolReadFileDone': 'Leu arquivo' })[key] ?? key;
    expect(formatToolPresentation(presentation, translate)).toBe('Lendo arquivo: arquivo.txt');
    expect(formatToolPresentation(presentation, translate, true)).toBe('Leu arquivo: arquivo.txt');
    expect(presentation.target?.kind).toBe('file');
  });
});
