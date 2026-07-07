import importlib.util
from pathlib import Path
import sys
import unittest
from unittest.mock import patch


PLUGIN_PATH = Path(__file__).with_name("plugin.py")
spec = importlib.util.spec_from_file_location("cognee_plugin", PLUGIN_PATH)
cognee_plugin = importlib.util.module_from_spec(spec)
assert spec.loader is not None
sys.modules[spec.name] = cognee_plugin
spec.loader.exec_module(cognee_plugin)


class CogneePluginReasoningTests(unittest.TestCase):
    def test_store_tool_plan_trace_writes_reasoning_and_tool_calls(self):
        params = {
            "agentName": "agent",
            "userId": "user",
            "chatId": "chat",
            "messages": [{"role": "user", "content": "look this up"}],
            "response": {
                "content": "I will fetch the page first.",
                "thinking": "Need current data; web_fetch is the right tool.",
                "hasTools": True,
                "tool_calls": [
                    {
                        "id": "call-1",
                        "type": "function",
                        "function": {
                            "name": "web_fetch",
                            "arguments": '{"url":"https://example.com"}',
                        },
                    }
                ],
            },
        }

        calls = []

        def fake_remember_entry(entry, dataset_name=None, session_id=None):
            calls.append((entry, dataset_name, session_id))
            return {"ok": True}

        with patch.object(cognee_plugin, "remember_entry", side_effect=fake_remember_entry):
            cognee_plugin.store_tool_plan_trace(params)

        self.assertEqual(len(calls), 1)
        entry, dataset_name, session_id = calls[0]
        self.assertEqual(dataset_name, "gru_user_agent")
        self.assertEqual(session_id, "user:agent:chat")
        self.assertEqual(entry["type"], "trace")
        self.assertEqual(entry["origin_function"], "assistant_tool_plan")
        self.assertEqual(entry["status"], "success")
        self.assertEqual(entry["method_params"]["phase"], "planned")
        self.assertIn("Need current data", entry["memory_context"])
        self.assertIn("web_fetch", entry["method_return_value"])
        self.assertIn("look this up", entry["memory_query"])
        self.assertFalse(entry["generate_feedback_with_llm"])

    def test_store_turn_skips_qa_but_stores_tool_plan_for_tool_response(self):
        params = {
            "agentName": "agent",
            "userId": "user",
            "chatId": "chat",
            "messages": [{"role": "user", "content": "search"}],
            "response": {
                "content": "",
                "thinking": "Search is needed.",
                "hasTools": True,
                "tool_calls": [
                    {
                        "id": "call-1",
                        "type": "function",
                        "function": {"name": "web_search", "arguments": '{"query":"search"}'},
                    }
                ],
            },
        }

        calls = []

        def fake_remember_entry(entry, dataset_name=None, session_id=None):
            calls.append(entry)
            return {"ok": True}

        with patch.object(cognee_plugin, "remember_entry", side_effect=fake_remember_entry):
            cognee_plugin.store_turn(params)

        self.assertEqual(len(calls), 1)
        self.assertEqual(calls[0]["origin_function"], "assistant_tool_plan")
        self.assertEqual(calls[0]["memory_context"], "Search is needed.")


if __name__ == "__main__":
    unittest.main()
