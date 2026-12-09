"""Converte metadados públicos do OpenRouter para o contrato do catálogo v1."""
import re


def chat_models(data):
    models = {}
    for remote in data:
        if "/api/v1/chat/completions" not in remote["endpoints"]:
            continue
        if "text" not in remote["architecture"]["output_modalities"]:
            continue
        name = remote["id"]
        if name in models:
            raise ValueError(f"ID OpenRouter repetido: {name}")
        models[name] = remote
    return models


def reasoning_default(reasoning):
    if reasoning.get("default_enabled") is True or reasoning.get("mandatory") is True:
        return reasoning.get("default_effort")
    return None


def route_metadata(remote):
    caps = {}
    for direction in ("input", "output"):
        for modality in remote["architecture"][direction + "_modalities"]:
            caps[f"{direction}.{modality}"] = "supported"
    params = {}
    # Uma lista vazia não estabelece o contrato dos roteadores dinâmicos.
    supported = remote.get("supported_parameters") or []
    reasoning = remote.get("reasoning") or {}
    if supported:
        for cap, key in (("tools.function_calling", "tools"), ("output.structured", "structured_outputs")):
            caps[cap] = "supported" if key in supported else "unsupported"
        if reasoning or "reasoning" in supported or "reasoning_effort" in supported:
            caps["reasoning"] = "supported"
        for key in ("temperature", "top_p", "reasoning_effort"):
            field = {"support": "supported" if key in supported else "unsupported"}
            if key in supported:
                if key == "reasoning_effort":
                    if choices := reasoning.get("supported_efforts"):
                        field["choices"] = list(reversed(choices))
                    default = reasoning_default(reasoning)
                else:
                    default = (remote.get("default_parameters") or {}).get(key)
                if default is not None:
                    field["default"] = default
            params[key] = field
    maximum = (remote.get("top_provider") or {}).get("max_completion_tokens")
    if maximum or {"max_tokens", "max_completion_tokens"}.intersection(supported):
        field = {"support": "supported" if {"max_tokens", "max_completion_tokens"}.intersection(supported) else "unknown"}
        if maximum:
            field["maximum"] = maximum
        params["max_output_tokens"] = field
    return caps, params


def route_model_id(name):
    # Escape reversível dos IDs remotos (p.ex. ~alias e :free) no alfabeto v1.
    identifier = re.sub(r"[^a-z0-9./-]", lambda match: "_" + match[0].encode().hex(), name)
    return "openrouter/" + identifier


def records(remote):
    name = remote["id"]
    canonical = route_model_id(name)
    model = {"id": canonical, "vendor": name.split("/")[0].lstrip("~"),
             "name": remote["name"], "status": "active", "capabilities": {}}
    if context := remote.get("context_length"):
        model["limits"] = {"context_tokens": context}
    caps, params = route_metadata(remote)
    route = {"server_profile_id": "openrouter", "api_format": "openai",
             "exposed_model_id": name, "canonical_model_id": canonical,
             "capability_overrides": caps, "parameter_overrides": params}
    if (remote.get("reasoning") or {}).get("supports_max_tokens") is True:
        route["supports_reasoning_budget"] = True
    return model, route
