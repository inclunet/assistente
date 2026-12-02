"""Conferir a descoberta de uma skill e um MCP pelo Codex no pacote de teste do Builder."""

import json
from pathlib import Path
import subprocess


def enviar(processo, mensagem):
    processo.stdin.write(json.dumps(mensagem) + "\n")
    processo.stdin.flush()


def solicitar(processo, numero, metodo, parametros):
    enviar(processo, {"id": numero, "method": metodo, "params": parametros})
    for linha in processo.stdout:
        resposta = json.loads(linha)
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
            "name": "manual",
            "source": {"source": "local", "path": "./pacote"},
            "policy": {"installation": "AVAILABLE", "authentication": "ON_INSTALL"},
            "category": "Productivity",
        }],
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
            resposta = solicitar(processo, 2, "plugin/read", {
                "marketplacePath": str(indice), "pluginName": "manual",
            })
            plugin = resposta["plugin"]
            skills = [skill["name"] for skill in plugin["skills"]]
            servidores = plugin["mcpServers"]
            # Codex qualifies each skill with its plugin name.
            if skills != ["manual:manual"] or servidores != ["aux"]:
                raise RuntimeError(f"Conteúdo descoberto: skills={skills}, servidores={servidores}")
        finally:
            processo.kill()


if __name__ == "__main__":
    main()
