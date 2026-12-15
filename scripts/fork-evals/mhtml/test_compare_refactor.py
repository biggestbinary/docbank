import copy, io, json, os, tempfile, unittest, contextlib
import compare_refactor as c

BASE = {
    "mistral_formats": ["pdf"], "catalog": ["pdf|x"], "detected": {"a.mhtml": "mhtml"}, "coverage": {"mhtml": {}},
    "catalog_local_only": ["vsd"], "budget": {"k1": {"units": 1}, "k2": {"error": "policy_rejected"}},
}


def run(before, after):
    with tempfile.TemporaryDirectory() as d:
        paths = []
        for name, value in (("b.json", before), ("a.json", after)):
            paths.append(os.path.join(d, name))
            json.dump(value, open(paths[-1], "w"))
        with contextlib.redirect_stdout(io.StringIO()):
            try:
                c.main(*paths)
            except SystemExit as exit:
                return exit.code
    return None


def after():
    value = copy.deepcopy(BASE)
    value["catalog_local_only"].append("mhtml")
    return value


class CompareRefactor(unittest.TestCase):
    def test_intended_change_passes(self):
        self.assertEqual(run(BASE, after()), 0)

    def test_budget_key_only_in_before_fails(self):
        value = after()
        del value["budget"]["k1"]
        self.assertEqual(run(BASE, value), 1)

    def test_budget_key_only_in_after_fails(self):
        value = after()
        value["budget"]["k3"] = {"units": 1}
        self.assertEqual(run(BASE, value), 1)

    def test_catalog_difference_fails(self):
        value = after()
        value["catalog"] = ["pdf|y"]
        self.assertEqual(run(BASE, value), 1)

    def test_candidate_difference_fails(self):
        value = after()
        value["mistral_formats"].append("mhtml")
        self.assertEqual(run(BASE, value), 1)

    def test_other_local_only_change_fails(self):
        value = after()
        value["catalog_local_only"].append("epub")
        self.assertEqual(run(BASE, value), 1)


if __name__ == "__main__":
    unittest.main()
