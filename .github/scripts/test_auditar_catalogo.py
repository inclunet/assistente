import unittest
from http.client import IncompleteRead
from unittest.mock import patch

from auditar_catalogo import audit, compare_route, main, output_maximum
from openrouter_vozes import audit_speech, speech_voices
from openrouter_catalogo import chat_models, records


class CatalogAuditTest(unittest.TestCase):
    def test_route_limits_and_effort_order(self):
        model = {"limits": {"max_output_tokens": 200, "context_tokens": 1000},
                 "capabilities": {"tools.function_calling": "supported"}}
        route = {"parameter_overrides": {"max_output_tokens": {"maximum": 400},
                                         "reasoning_effort": {"support": "supported", "choices": ["low", "high"], "default": "low"}}}
        remote = {"context_length": 1000, "top_provider": {"max_completion_tokens": 400},
                  "supported_parameters": ["tools", "reasoning_effort"],
                  "reasoning": {"default_enabled": True, "supported_efforts": ["high", "low"], "default_effort": "low"}}
        self.assertEqual(list(compare_route(model, route, remote)), [])
        remote["reasoning"]["default_effort"] = "high"
        del remote["context_length"]
        problems = list(compare_route(model, route, remote))
        self.assertEqual(len(problems), 2)
        self.assertIn("fonte sem valor", problems[0])
        self.assertIn("default", problems[1])

        remote["supported_parameters"].remove("reasoning_effort")
        self.assertTrue(any("reasoning_effort.support" in issue for issue in compare_route(model, route, remote)))

    def test_speech_matches_voice_and_format_on_the_same_endpoint(self):
        def endpoint(fmt, voices, turns="optional"):
            return {"input_modalities": [{"type": "text", "turns": turns}], "output_modalities": [{
                "type": "speech", "supported_parameters": {
                    "voice": {"type": "enum", "values": voices}, "response_format": {"values": [fmt]}}}]}
        remote = {"id": "vendor/speech", "endpoints": [endpoint("mp3", ["Ana", "Bia"]),
                  endpoint("wav", ["Lia"]), endpoint("mp3", ["Gui"], "required")]}
        self.assertEqual(speech_voices([remote]), {"vendor/speech": ["Ana", "Bia"]})
        route = {"server_profile_id": "openrouter", "api_format": "openai", "exposed_model_id": "vendor/speech",
                 "selection_mode": "model_and_voice", "voices": {"completeness": "partial", "items": [{"id": "Bia"}, {"id": "Ana"}]}}
        self.assertEqual(audit_speech([route], [remote]), [])
        route["voices"]["completeness"] = "complete"
        self.assertTrue(audit_speech([route], [remote]))
        route["voices"]["completeness"] = "partial"
        self.assertTrue(audit_speech([], [remote]))
        remote["endpoints"] = [endpoint("wav", ["Ana", "Bia"])]
        self.assertTrue(audit_speech([route], [remote]))

    def test_speech_failure_preserves_chat_report_and_failure(self):
        for error in (TimeoutError("timeout"), IncompleteRead(b"parcial", 10)):
            with self.subTest(error=error):
                with patch.dict("os.environ", {"GITHUB_STEP_SUMMARY": ""}), \
                     patch("auditar_catalogo.fetch_models", side_effect=[[], error]), \
                     patch("auditar_catalogo.audit", return_value=(["divergência de chat"], [])), \
                     patch("builtins.print") as report:
                    self.assertTrue(main())
                self.assertIn("divergência de chat", report.call_args.args[0])
                self.assertIn("síntese: falha", report.call_args.args[0])

    def test_output_contract_precedence(self):
        model = {"limits": {"max_output_tokens": 200}, "parameters": {"max_output_tokens": {"maximum": 300}}}
        self.assertEqual(output_maximum(model, {}), 200)
        self.assertIsNone(output_maximum(model, {"parameter_overrides": {"max_output_tokens": {"support": "supported"}}}))

    def test_new_chat_route_and_imported_metadata(self):
        remote = {
            "id": "~vendor/model:free", "name": "Modelo", "endpoints": ["/api/v1/chat/completions"],
            "architecture": {"input_modalities": ["text", "image"], "output_modalities": ["text"]},
            "supported_parameters": ["reasoning_effort", "temperature", "tools"],
            "reasoning": {"default_enabled": True, "supported_efforts": ["high", "low"], "default_effort": "low"},
            "default_parameters": {"temperature": 0, "top_p": 1}, "context_length": 4096,
            "top_provider": {"max_completion_tokens": 1024},
        }
        batch = dict(remote, id="vendor/model:batch", endpoints=["/api/v1/batches"])
        catalog = {"servers": [], "models": [], "exposures": []}
        self.assertEqual(len(audit(catalog, [remote, batch])[0]), 1)
        model, route = records(remote)
        self.assertEqual(route["exposed_model_id"], "~vendor/model:free")
        self.assertEqual(model["id"], route["canonical_model_id"])
        self.assertEqual(route["capability_overrides"]["input.image"], "supported")
        fields = route["parameter_overrides"]
        self.assertEqual(fields["temperature"]["default"], 0)
        self.assertEqual(fields["top_p"], {"support": "unsupported"})
        self.assertEqual(fields["max_output_tokens"], {"support": "unknown", "maximum": 1024})
        self.assertEqual(fields["reasoning_effort"]["choices"], ["low", "high"])
        catalog.update(models=[model], exposures=[route])
        self.assertEqual(audit(catalog, [remote, batch])[0], [])
        remote["reasoning"]["default_enabled"] = False
        self.assertNotIn("default", records(remote)[1]["parameter_overrides"]["reasoning_effort"])
        del remote["reasoning"]["default_enabled"]
        self.assertNotIn("default", records(remote)[1]["parameter_overrides"]["reasoning_effort"])
        model["id"] = route["canonical_model_id"] = "shared"
        model["capabilities"]["input.audio"] = "supported"
        self.assertTrue(any("input.audio" in issue for issue in audit(catalog, [remote])[0]))
        remote["supported_parameters"].append("top_p")
        del fields["top_p"]
        model["parameters"] = {"temperature": fields.pop("temperature"),
                               "top_p": {"support": "supported", "default": 1, "maximum": 1}}
        self.assertFalse(any("conferir top_p" in issue for issue in audit(catalog, [remote])[0]))
        self.assertFalse(any("conferir temperature" in issue for issue in audit(catalog, [remote])[0]))
        fields["max_output_tokens"]["support"] = "supported"
        del remote["top_provider"]["max_completion_tokens"]
        del fields["max_output_tokens"]["maximum"]
        self.assertTrue(any("max_output_tokens deixou" in issue for issue in audit(catalog, [remote])[0]))
        fields["max_output_tokens"]["maximum"] = remote["top_provider"]["max_completion_tokens"] = 1024
        self.assertTrue(any("conferir max_output_tokens" in issue for issue in audit(catalog, [remote])[0]))
        remote.pop("reasoning")
        del route["parameter_overrides"]["reasoning_effort"]
        self.assertTrue(any("reasoning_effort.support" in issue for issue in audit(catalog, [remote])[0]))
        route["api_format"] = "openai_responses"
        self.assertTrue(any("sem associação" in issue for issue in audit(catalog, [remote])[0]))
        remote["supported_parameters"] = []
        self.assertTrue(audit(catalog, [remote])[0])
        self.assertNotIn("reasoning_effort", records(remote)[1]["parameter_overrides"])
        with self.assertRaises(ValueError):
            chat_models([remote, remote])

    def test_missing_and_manual_routes(self):
        route = {"server_profile_id": "openrouter", "api_format": "openai",
                 "exposed_model_id": "vendor/model", "canonical_model_id": "vendor/model"}
        catalog = {"models": [{"id": "vendor/model"}], "chatgpt_reasoning": {"model": {}},
                   "servers": [{"id": "vendor", "api_format": "openai", "default_model_id": "other"}],
                   "exposures": [route, dict(route, server_profile_id="vendor")]}
        issues, manual = audit(catalog, [])
        self.assertEqual(len(issues), 2)
        self.assertIn("ID ausente", issues[0])
        self.assertIn("sem associação", issues[1])
        self.assertEqual(manual, ["vendor / vendor/model", "Login ChatGPT / model"])
