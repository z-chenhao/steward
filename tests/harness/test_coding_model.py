"""Safety interleavings and an independently broken claim fence."""
import unittest

from coding_verification_model import explore
from verify_coding_model import ROOT, claim_fence_mutant


class CodingVerificationModelTests(unittest.TestCase):
    def test_all_bounded_interleavings_preserve_receipt_and_non_replay(self):
        result = explore()
        self.assertTrue(result['valid'], result)
        self.assertGreater(result['states'], 50, 'empty or sequential exploration is insufficient')
        self.assertGreater(result['transitions'], result['states'])

    def test_ignoring_ownership_finds_a_late_receipt_counterexample(self):
        result = explore(stale_receipt=True)
        self.assertFalse(result['valid'])
        self.assertEqual(result['property'], 'receipt_requires_current_authority')
        actions = [step['action'] for step in result['counterexample']]
        self.assertIn('dispatch', actions)
        self.assertIn('takeover', actions)
        self.assertEqual(actions[-1], 'accept_receipt')
        final = result['counterexample'][-1]['state']
        self.assertNotEqual(final['owner'], final['epoch'])
        self.assertTrue(final['closed'], 'cleanup alone cannot authorize a receipt')

    def test_overlay_changes_only_claim_identity_in_current_sql(self):
        original = (ROOT / 'internal/agent/sqlite/runs.go').read_text()
        mutant = claim_fence_mutant(original)
        self.assertEqual(mutant.count('? IS NOT NULL AND ?>=0'), 1)
        self.assertEqual(mutant.replace('? IS NOT NULL AND ?>=0', 'c.token=? AND c.epoch=?'), original)
        with self.assertRaisesRegex(RuntimeError, 'exactly one source boundary'):
            claim_fence_mutant(mutant)
