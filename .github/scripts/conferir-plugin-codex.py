"""Conferir no Codex a descoberta dos pacotes remoto e local gerados pelo Builder."""

import json
from pathlib import Path
import subprocess
import time


def enviar(processo, mensagem):
    processo.stdin.write(json.dumps(mensagem) + "\n")
    processo.stdin.flush()


def solicitar(processo, numero, metodo, parametros):
    enviar(processo, {"id": numero, "method": metodo, "params": parametros})
    for linha in processo.stdout:
        resposta = json.loads(linha)
        if resposta.get("method") == "mcpServer/startupStatus/updated":
            evento = resposta["params"]
            if evento.get("status") == "failed":
                raise RuntimeError(f"Falha na inicialização de {evento['name']}: {evento.get('error')}")
        if resposta.get("id") == numero:
            if "error" in resposta:
                raise RuntimeError(f"{metodo}: {resposta['error']}")
            return resposta["result"]
    raise RuntimeError(f"Codex encerrou antes de responder a {metodo}")


def main():
    pasta = Path.cwd()
    indice = pasta / ".agents/plugins/marketplace.json"
    indice.parent.mkdir(parents=True, exist_ok=True)
    indice.write_text(json.dumps({
        "name": "builder-ci",
        "interface": {"displayName": "Builder CI"},
        "plugins": [{
            "name": nome,
            "source": {"source": "local", "path": caminho},
            "policy": {"installation": "AVAILABLE", "authentication": "ON_INSTALL"},
            "category": "Productivity",
        } for nome, caminho in [("manual", "./pacote"), ("local-kit", "./local-kit"), ("assembled", "./hook-kit/codex")]],
    }), encoding="utf-8")

    codex = pasta / "leitor-codex/node_modules/.bin/codex"
    with subprocess.Popen([codex, "app-server"], stdin=subprocess.PIPE,
                          stdout=subprocess.PIPE, encoding="utf-8") as processo:
        try:
            solicitar(processo, 1, "initialize", {
                "clientInfo": {"name": "builder-ci", "version": "1"},
                "capabilities": {"experimentalApi": True},
            })
            enviar(processo, {"method": "initialized"})
            # Codex qualifies each skill with its plugin name.
            esperados = [("manual", ["manual:manual"], ["aux"]), ("local-kit", [], ["local"])]
            for numero, (nome, skills, servidores) in enumerate(esperados, start=2):
                resposta = solicitar(processo, numero, "plugin/read", {
                    "marketplacePath": str(indice), "pluginName": nome,
                })
                plugin = resposta["plugin"]
                descobertas = [skill["name"] for skill in plugin["skills"]]
                if descobertas != skills or plugin["mcpServers"] != servidores:
                    raise RuntimeError(f"{nome}: skills={descobertas}, servidores={plugin['mcpServers']}")
            solicitar(processo, 100, "plugin/install", {
                "marketplacePath": str(indice), "pluginName": "assembled",
            })
            listagem = solicitar(processo, 101, "hooks/list", {"cwds": [str(pasta)]})
            hooks = [hook for grupo in listagem["data"] for hook in grupo["hooks"]
                     if hook.get("pluginId") == "assembled@builder-ci"]
            if len(hooks) != 1 or hooks[0].get("matcher") != "^Bash$" or hooks[0].get("handlerType") != "command":
                raise RuntimeError(f"Hook da pasta codex/ ausente ou incorreto: {hooks}")
            solicitar(processo, 4, "plugin/install", {
                "marketplacePath": str(indice), "pluginName": "local-kit",
            })
            thread = solicitar(processo, 5, "thread/start", {"cwd": str(pasta)})
            contexto = {"threadId": thread["thread"]["id"]}
            uri = "fixture://builder/asset"
            prazo = time.monotonic() + 20
            numero = 6
            while True:
                inventario = solicitar(processo, numero, "mcpServerStatus/list", contexto)
                servidores = [s["name"] for s in inventario["data"]
                              if any(r["uri"] == uri for r in s["resources"])]
                numero += 1
                if servidores or time.monotonic() >= prazo:
                    break
                time.sleep(0.25)
            if len(servidores) != 1:
                estados = [(s["name"], s["runtimeStatus"]) for s in inventario["data"]]
                raise RuntimeError(f"Esperado um servidor com {uri}, estados: {estados}")
            recurso = solicitar(processo, numero, "mcpServer/resource/read", {
                **contexto, "server": servidores[0], "uri": uri,
            })
            conteudo, = recurso["contents"]
            resultado = json.loads(conteudo["text"])
            if conteudo["uri"] != uri or resultado["asset"] != "asset":
                raise RuntimeError(f"Conteúdo incorreto: {conteudo}")
            pid = resultado["pid"]
            if not isinstance(pid, int) or pid <= 1 or not Path(f"/proc/{pid}").exists():
                raise RuntimeError("O servidor não informou um processo ativo")
        finally:
            processo.stdin.close()
            try:
                status = processo.wait(timeout=10)
                if status:
                    raise RuntimeError(f"Codex encerrou com código {status}")
            except subprocess.TimeoutExpired:
                processo.kill()
                processo.wait()
                raise
    for _ in range(50):
        if not Path(f"/proc/{pid}").exists():
            return
        time.sleep(0.1)
    raise RuntimeError(f"O processo MCP {pid} permaneceu após o encerramento do Codex")


if __name__ == "__main__":
    main()
