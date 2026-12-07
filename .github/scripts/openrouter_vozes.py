"""Rotas públicas de síntese utilizáveis com texto, uma voz e saída MP3."""
SOURCE = "https://openrouter.ai/api/v1/audio/speech/models"


def speech_voices(models):
    result = {}
    seen = set()
    for model in models:
        name = model["id"]
        if name in seen:
            raise ValueError(f"Modelo de voz duplicado: {name}")
        seen.add(name)
        voices = set()
        for endpoint in model["endpoints"]:
            if not any(item["type"] == "text" and item.get("turns") != "required"
                       for item in endpoint["input_modalities"]):
                continue
            for output in endpoint["output_modalities"]:
                if output["type"] != "speech":
                    continue
                parameters = output["supported_parameters"]
                if "mp3" in parameters.get("response_format", {}).get("values", []):
                    voice = parameters.get("voice", {})
                    if voice.get("type") == "enum":
                        voices.update(voice["values"])
        if voices:
            result[name] = sorted(voices)
    return result


def audit_speech(routes, upstream):
    expected = speech_voices(upstream)
    published = {r["exposed_model_id"]: r for r in routes if r["server_profile_id"] == "openrouter"
                 and r["api_format"] == "openai" and r.get("selection_mode")}
    issues = []
    for name in sorted(expected.keys() | published.keys()):
        if name not in published:
            detail = "nova rota de síntese com voz selecionável e MP3"
        elif name not in expected:
            detail = "rota deixou de anunciar voz e MP3 no mesmo endpoint de síntese"
        else:
            route = published[name]
            ids = {item["id"] for item in route.get("voices", {}).get("items", [])}
            if (route["selection_mode"] == "model_and_voice" and route.get("voices", {}).get("completeness") == "partial"
                    and ids == set(expected[name])):
                continue
            detail = "conferir modo de seleção, completude e IDs de voz publicados"
        issues.append(f"OpenRouter / {name}: {detail}")
    return issues
