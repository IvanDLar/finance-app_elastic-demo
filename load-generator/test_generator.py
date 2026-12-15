import threading
import unittest
from unittest.mock import patch

import generator


class GeneratorTests(unittest.TestCase):
    def test_reuses_users_and_creates_missing_ones(self):
        calls = []
        def fake_request(method, url, payload=None):
            calls.append((method, url, payload))
            if method == 'GET':
                return [{'email': 'loadtest-0001@example.test', 'id': 'first'}]
            return {'id': 'second'}
        with patch.object(generator, 'request', side_effect=fake_request):
            self.assertEqual(generator.prepare_users('http://users', 2), ['first', 'second'])
        self.assertEqual([call[0] for call in calls], ['GET', 'POST'])

    def test_worker_creates_and_lists_for_assigned_user(self):
        calls = []
        def fake_request(method, url, payload=None):
            calls.append((method, url, payload))
            return {}
        with patch.object(generator, 'request', side_effect=fake_request), patch('generator.random.Random.uniform', return_value=0):
            generator.worker(1, 'user-id', 'http://gateway', 1, 1, threading.Event())
        self.assertEqual([call[0] for call in calls], ['POST', 'GET'])
        self.assertEqual(calls[0][2]['user_id'], 'user-id')
        self.assertIn('user_id=user-id', calls[1][1])
        self.assertTrue(calls[0][2]['description'].startswith('[loadtest]'))


if __name__ == '__main__':
    unittest.main()
