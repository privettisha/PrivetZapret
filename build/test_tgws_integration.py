"""Run against the pinned, patched tgws source before packaging either OS."""
import contextlib
import io
import logging
import os
import sys
import unittest
from pathlib import Path
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'tgws'))
from proxy import tg_ws_proxy as proxy


class ManagedProxyTests(unittest.TestCase):
    def test_missing_key_fails_before_network_start(self):
        for value in ('', '  '):
            with self.subTest(value=value), patch.dict(os.environ, {'PRIVET_TG_SECRET': value}), patch.object(sys, 'argv', ['PrivetTgWs']), contextlib.redirect_stderr(io.StringIO()), patch.object(proxy.asyncio, 'run') as run:
                with self.assertRaises(SystemExit) as result:
                    proxy.main()
                self.assertEqual(result.exception.code, 2)
                run.assert_not_called()

    def test_websocket_route_and_key_are_applied(self):
        key = '0123456789abcdef0123456789abcdef'
        async def inspect_config():
            config = proxy.proxy_config
            self.assertEqual(config.host, '127.0.0.1')
            self.assertEqual(config.secret, key)
            self.assertEqual(config.dc_redirects, {})
            self.assertEqual(config.pool_size, 0)
            self.assertFalse(config.h2_enabled)
            self.assertTrue(config.fallback_cfproxy)
            self.assertNotIn('PRIVET_TG_SECRET', os.environ)
        args = ['PrivetTgWs', '--host', '127.0.0.1', '--dc-ip', '--pool-size', '0', '--no-h2']
        root = logging.getLogger()
        handlers, level = list(root.handlers), root.level
        try:
            with patch.dict(os.environ, {'PRIVET_TG_SECRET': key}), patch.object(sys, 'argv', args), patch.object(proxy, '_run', inspect_config):
                proxy.main()
        finally:
            for handler in root.handlers[:]:
                if handler not in handlers:
                    root.removeHandler(handler)
                    handler.close()
            root.setLevel(level)


if __name__ == '__main__':
    unittest.main()
