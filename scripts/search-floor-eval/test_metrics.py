"""Checks for the pure metric functions in eval.py (python3 -m unittest)."""
import importlib.util, os, unittest

spec = importlib.util.spec_from_file_location("floor_eval", os.path.join(os.path.dirname(__file__), "eval.py"))
floor_eval = importlib.util.module_from_spec(spec)
spec.loader.exec_module(floor_eval)


class MetricTests(unittest.TestCase):
    def test_recall_at_k_counts_relevant_names_inside_the_cutoff(self):
        self.assertEqual(floor_eval.recall_at_k(["a", "x", "b"], {"a", "b", "c"}, 2), 1 / 3)
        self.assertEqual(floor_eval.recall_at_k(["a", "x", "b"], {"a", "b", "c"}, 10), 2 / 3)

    def test_reciprocal_rank_uses_the_first_relevant_name(self):
        self.assertEqual(floor_eval.reciprocal_rank(["x", "b", "a"], {"a", "b"}), 1 / 2)
        self.assertEqual(floor_eval.reciprocal_rank(["x"], {"a"}), 0.0)

    def test_absent_accuracy_requires_zero_results(self):
        self.assertEqual(floor_eval.absent_accuracy([[], ["x"], []]), 2 / 3)
        self.assertEqual(floor_eval.absent_accuracy([]), None)

    def test_score_presence_counts_only_hits_a_lane_returned(self):
        hits = [
            {"lexical_rank": 1, "lexical_score": 2.0},
            {"lexical_rank": 2},
            {"semantic_rank": 1, "semantic_score": 0.5},
            {"semantic_rank": 2, "semantic_score": 0.4},
        ]
        self.assertEqual(floor_eval.score_presence(hits), {"lexical": [1, 2], "semantic": [2, 2]})

    def test_choose_floor_is_the_lowest_floor_that_keeps_recall_and_rejects_every_absent_query(self):
        rows = [
            {"floor": None, "absent": 0.0, "recall": 0.9},
            {"floor": 0.1, "absent": 0.5, "recall": 0.9},
            {"floor": 0.2, "absent": 1.0, "recall": 0.9},
            {"floor": 0.4, "absent": 1.0, "recall": 0.6},
        ]
        self.assertEqual(floor_eval.choose_floor(rows), 0.2)
        self.assertIsNone(floor_eval.choose_floor(rows[:2]))


if __name__ == "__main__":
    unittest.main()
