"""Checks for the pure helpers in eval.py (python3 -m unittest)."""
import importlib.util, os, unittest

spec = importlib.util.spec_from_file_location("retained_eval", os.path.join(os.path.dirname(__file__), "eval.py"))
retained = importlib.util.module_from_spec(spec)
spec.loader.exec_module(retained)


class HelperTests(unittest.TestCase):
    def test_percentile_uses_nearest_rank(self):
        values = [5, 1, 4, 2, 3]
        self.assertEqual(retained.percentile(values, 0.5), 3)
        self.assertEqual(retained.percentile(values, 0.95), 5)
        self.assertEqual(retained.percentile([7], 0.5), 7)

    def test_documents_use_unique_words_per_version(self):
        docs = retained.documents(24)
        first = {d[1] for d in docs}
        second = {d[2] for d in docs}
        self.assertEqual(len(first), 24)
        self.assertEqual(len(second), 24)
        self.assertFalse(first & second)


if __name__ == "__main__":
    unittest.main()
