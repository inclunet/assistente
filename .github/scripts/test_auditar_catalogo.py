import unittest

from auditar_catalogo import audit, compare_route, output_maximum


class CatalogAuditTest(unittest.TestCase):
    def test_route_limits_and_effort_order(self):
        model = {"limits": {"max_output_tokens": 200, "context_tokens": 1000},
                 "capabilities": {"tools.function_calling": "supported"}}
        route = {"parameter_overrides": {"max_output_tokens": {"maximum": 400},
                                         "reasoning_effort": {"support": "supported", "choices": ["low", "high"], "default": "low"}}}
        remote = {"context_length": 1000, "top_provider": {"max_completion_tokens": 400},
                  "supported_parameters": ["tools", "reasoning_effort"],
                  "reasoning": {"supported_efforts": ["high", "low"], "default_effort": "low"}}
        self.assertEqual(list(compare_route(model, route, remote)), [])
        remote["reasoning"]["default_effort"] = "high"
        del remote["context_length"]
        problems = list(compare_route(model, route, remote))
        self.assertEqual(len(problems), 2)
        self.assertIn("fonte sem valor", problems[0])
        self.assertIn("default", problems[1])

        remote["supported_parameters"].remove("reasoning_effort")
        self.assertTrue(any("reasoning_effort.support" in issue for issue in compare_route(model, route, remote)))

    def test_output_contract_precedence(self):
        model = {"limits": {"max_output_tokens": 200}, "parameters": {"max_output_tokens": {"maximum": 300}}}
        self.assertEqual(output_maximum(model, {}), 200)
        self.assertIsNone(output_maximum(model, {"parameter_overrides": {"max_output_tokens": {"support": "supported"}}}))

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
