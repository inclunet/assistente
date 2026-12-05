// Servidor de aferição do ZIP. Usa somente os módulos nativos do Node.
const fs = require('node:fs');
const readline = require('node:readline');

const resource = { uri: 'fixture://builder/asset', name: 'asset', mimeType: 'text/plain' };
const input = readline.createInterface({ input: process.stdin });
input.on('line', (line) => {
  const { id, method, params } = JSON.parse(line);
  if (id === undefined) return;
  let result;
  switch (method) {
    case 'initialize':
      result = {
        protocolVersion: params.protocolVersion,
        capabilities: { resources: {}, tools: {} },
        serverInfo: { name: 'builder-ci', version: '1' },
      };
      break;
    case 'ping':
      result = {};
      break;
    case 'tools/list':
      result = { tools: [] };
      break;
    case 'resources/list':
      result = { resources: [resource] };
      break;
    case 'resources/templates/list':
      result = { resourceTemplates: [] };
      break;
    case 'resources/read':
      if (params.uri === resource.uri) {
        const asset = fs.readFileSync('prod', 'utf8');
        result = { contents: [{ uri: resource.uri, text: JSON.stringify({ asset, pid: process.pid }) }] };
      }
      break;
  }
  const response = result === undefined
    ? { error: { code: -32601, message: 'Unsupported request' } }
    : { result };
  process.stdout.write(JSON.stringify({ jsonrpc: '2.0', id, ...response }) + '\n');
});
