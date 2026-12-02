"""Conferir no Codex a descoberta dos pacotes remoto e local gerados pelo Builder."""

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
            "name": nome,
            "source": {"source": "local", "path": caminho},
            "policy": {"installation": "AVAILABLE", "authentication": "ON_INSTALL"},
            "category": "Productivity",
        } for nome, caminho in [("manual", "./pacote"), ("local-kit", "./local-kit")]],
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
        finally:
            processo.kill()


if __name__ == "__main__":
    main()
