"""Negative controls for evidence that previously let failed drills pass."""
import importlib.util
from pathlib import Path
import subprocess
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("observe", Path(__file__).with_name("lab-observe.py"))
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class Observations(unittest.TestCase):
    def test_response_failure_and_output_text_cannot_prove_session_closure(self):
        self.assertEqual(module.observe("session-state", [], '200 {"closed":false,"frames":[{"op":"data","data":"404"}]}'), "open")
        self.assertEqual(module.observe("session-state", [], '200 {"closed":true,"frames":[]}'), "closed")
        for command, args, raw in (
            ("session-absent", ["x"], '500 {"error":"unavailable"}'),
            ("session-state", [], '503 {"closed":true,"frames":[]}'),
            ("cli-error", ["409", "DEVICE_OFFLINE"], "connection refused"),
            ("cli-error", ["409", "DEVICE_OFFLINE"], 'broker 403: {"error":"DEVICE_OFFLINE"}'),
        ):
            with self.subTest(command=command, raw=raw), self.assertRaises(ValueError):
                module.observe(command, args, raw)

    def test_missing_or_ambiguous_device_is_not_offline(self):
        for raw in ('[]', '[{"device_id":"x","route":"native"}]', '[{"device_id":"x","route":"native","online":"false"}]'):
            with self.subTest(raw=raw), self.assertRaises(ValueError):
                module.observe("device", ["x", "native"], raw)
        self.assertEqual(module.observe("device", ["x", "native"], '[{"device_id":"x","route":"native","online":false}]'), "offline")

    def test_process_inspector_failure_is_not_absence(self):
        for command in ("children", "process"):
            for result in (subprocess.CompletedProcess([], 2, "", ""), subprocess.CompletedProcess([], 1, "", "inspection failed")):
                with self.subTest(command=command, result=result), patch.object(module.subprocess, "run", return_value=result), self.assertRaises(ValueError):
                    module.observe(command, ["123"], "")
            with patch.object(module.subprocess, "run", return_value=subprocess.CompletedProcess([], 1, "", "")):
                self.assertEqual(module.observe(command, ["123"], ""), "" if command == "children" else "absent")


if __name__ == "__main__":
    unittest.main()
