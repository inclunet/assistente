"""Auditoria editorial das rotas públicas. Executar na raiz do repositório."""
import json
from http.client import HTTPException
import os
import sys
from pathlib import Path
from urllib.request import urlopen

from openrouter_vozes import SOURCE as SPEECH_SOURCE, audit_speech
from openrouter_catalogo import chat_models, reasoning_default, records, route_metadata, route_model_id

SOURCE = "https://openrouter.ai/api/v1/models"
CATALOG = Path("docs/static/json/assistente-catalog.json")


def output_maximum(model, route):
    overrides = route.get("parameter_overrides", {})
    if "max_output_tokens" in overrides:
        return overrides["max_output_tokens"].get("maximum")
    field = model.get("parameters", {}).get("max_output_tokens", {})
    values = [field.get("maximum")]
    if field.get("support") != "unsupported":
        values.append(model.get("limits", {}).get("max_output_tokens"))
    return min((value for value in values if value is not None), default=None)


def effective_parameters(model, route):
    params = dict(model.get("parameters", {}))
    maximum = output_maximum(model, {})
    if maximum is not None:
        field = params.get("max_output_tokens", {"support": "unknown"})
        params["max_output_tokens"] = field | {"maximum": maximum}
    return params | route.get("parameter_overrides", {})


def compare_route(model, route, remote):
    limits = model.get("limits", {})
    params = effective_parameters(model, route)
    caps = model.get("capabilities", {}) | route.get("capability_overrides", {})
    effort = params.get("reasoning_effort", {})
    reasoning = remote.get("reasoning") or {}
    supported = remote.get("supported_parameters") or None
    tools = None if supported is None else ("supported" if "tools" in supported else "unsupported")
    checks = [
        ("context_tokens", limits.get("context_tokens"), remote.get("context_length")),
        ("max_output_tokens", output_maximum(model, route),
         (remote.get("top_provider") or {}).get("max_completion_tokens")),
        ("tools.function_calling", caps.get("tools.function_calling"), tools),
        ("reasoning_effort.choices", sorted(effort.get("choices", [])),
         sorted(reasoning["supported_efforts"]) if reasoning.get("supported_efforts") is not None else None),
        ("reasoning_effort.default", effort.get("default"), reasoning_default(reasoning)),
    ]
    if effort or supported and "reasoning_effort" in supported:
        accepts_effort = None if supported is None else ("supported" if "reasoning_effort" in supported else "unsupported")
        checks.append(("reasoning_effort.support", effort.get("support"), accepts_effort))
    for field, local, published in checks:
        if published is None:
            if local:
                yield f"{field}: fonte sem valor para conferir {local!r}"
        elif local != published:
            yield f"{field}: catálogo {local!r}, fonte {published!r}"


def audit(catalog, upstream):
    models = {m["id"]: m for m in catalog["models"]}
    remote = chat_models(upstream)
    routes = catalog["exposures"]
    issues, manual = [], []
    tracked = {r["exposed_model_id"] for r in routes
               if r["server_profile_id"] == "openrouter" and r["api_format"] == "openai"}
    for name in sorted(remote.keys() - tracked):
        issues.append(f"OpenRouter / {name}: rota de chat sem associação")
    for route in routes:
        server, name = route["server_profile_id"], route["exposed_model_id"]
        if server != "openrouter" or route["api_format"] != "openai":
            manual.append(f"{server} / {name}")
        elif route.get("selection_mode") and name not in remote:
            continue  # A rota de síntese é conferida no diretório de voz.
        elif name not in remote:
            issues.append(f"OpenRouter / {name}: ID ausente na listagem pública")
        elif route["canonical_model_id"] == route_model_id(name):
            expected_model, expected_route = records(remote[name])
            for subject, local, expected in (("modelo", models[route["canonical_model_id"]], expected_model),
                                             ("rota", route, expected_route)):
                for key in sorted(local.keys() | expected.keys()):
                    if local.get(key) != expected.get(key):
                        issues.append(f"OpenRouter / {name}: {subject}.{key}: catálogo {local.get(key)!r}, fonte {expected.get(key)!r}")
        else:
            if bool(route.get("supports_reasoning_budget")) != ((remote[name].get("reasoning") or {}).get("supports_max_tokens") is True):
                issues.append(f"OpenRouter / {name}: conferir orçamento numérico de raciocínio")
            caps, params = route_metadata(remote[name])
            effective_caps = models[route["canonical_model_id"]].get("capabilities", {}) | route.get("capability_overrides", {})
            for key, value in effective_caps.items():
                if key.startswith(("input.", "output.")) and key != "output.structured" and value == "supported" and key not in caps:
                    issues.append(f"OpenRouter / {name}: modalidade {key} deixou de ser anunciada")
            for key, value in caps.items():
                if effective_caps.get(key) != value:
                    issues.append(f"OpenRouter / {name}: capacidade {key} deve ser {value}")
            effective = effective_parameters(models[route["canonical_model_id"]], route)
            for key in ("temperature", "top_p", "max_output_tokens"):
                expected = params.get(key)
                field = effective.get(key, {})
                attributes = ("support", "maximum") if key == "max_output_tokens" else ("support", "default")
                if expected is not None and any(field.get(k) != expected.get(k) for k in attributes):
                    issues.append(f"OpenRouter / {name}: conferir {key} com {expected!r}")
                elif expected is None and field.get("support") == "supported":
                    issues.append(f"OpenRouter / {name}: {key} deixou de ser anunciado")
            for detail in compare_route(models[route["canonical_model_id"]], route, remote[name]):
                issues.append(f"OpenRouter / {name}: {detail}")
    for server in catalog["servers"]:
        default = server.get("default_model_id")
        if default and not any((r["server_profile_id"], r["api_format"], r["exposed_model_id"]) ==
                               (server["id"], server["api_format"], default) for r in routes):
            issues.append(f"{server['id']}: modelo padrão {default} sem associação")
    manual.extend(f"Login ChatGPT / {name}" for name in catalog.get("chatgpt_reasoning", {}))
    return issues, manual


def fetch_models(url):
    with urlopen(url, timeout=30) as response:
        data = json.load(response)["data"]
    if not isinstance(data, list) or not data:
        raise ValueError("OpenRouter retornou uma listagem inválida ou vazia")
    return data


def main():
    catalog = json.loads(CATALOG.read_text(encoding="utf-8"))
    issues, manual = audit(catalog, fetch_models(SOURCE))
    try:
        issues.extend(audit_speech(catalog["exposures"], fetch_models(SPEECH_SOURCE)))
    except (HTTPException, OSError, ValueError, KeyError, TypeError, AttributeError) as error:
        issues.append(f"OpenRouter / síntese: falha ao consultar ou interpretar a listagem: {error}")
    # An indented Markdown block treats provider metadata as text in Actions.
    lines = [f"## Catálogo {catalog['catalog_version']}", "", "### Divergências", ""]
    lines.extend("    " + line for entry in issues or ["Nenhuma nos campos comparados."] for line in entry.splitlines())
    lines.extend(["", "### Conferir na fonte da rota", ""])
    lines.extend("    " + item for item in manual)
    report = "\n".join(lines) + "\n"
    print(report)
    if summary := os.getenv("GITHUB_STEP_SUMMARY"):
        with open(summary, "a", encoding="utf-8") as stream:
            stream.write(report)
    return bool(issues)


if __name__ == "__main__":
    sys.exit(main())
