import asyncio
import importlib.util
import unittest
from unittest.mock import AsyncMock, Mock, patch

HAS_DEPENDENCIES = all(importlib.util.find_spec(name) for name in ("telethon", "dotenv", "aiohttp", "pytz"))


@unittest.skipUnless(HAS_DEPENDENCIES, "Install requirements.txt to test reconnect")
class InfiniteRetryTests(unittest.TestCase):
    """Telethon mặc định connection_retries=5: mất mạng lâu hơn thế là bỏ cuộc hẳn."""

    def setUp(self):
        import helper_bot
        import profile_engine
        self.helper = helper_bot
        self.engine_module = profile_engine

    def test_userbot_client_retries_forever(self):
        captured = {}

        def fake_client(*args, **kwargs):
            captured.update(kwargs)
            return Mock()

        engine = self.engine_module.ProfileEngine()
        state = Mock(config={"API_ID": "123", "API_HASH": "abc", "SESSION_STRING": "s"})
        state.reload_config = Mock()
        with patch.object(self.engine_module, "state", state):
            with patch.object(self.engine_module, "TelegramClient", side_effect=fake_client):
                with patch.object(self.engine_module, "StringSession", Mock()):
                    with patch.object(engine, "_loop", AsyncMock()):
                        with patch.object(self.engine_module.asyncio, "create_task", Mock()):
                            client = Mock()
                            client.connect = AsyncMock(return_value=True)
                            client.is_user_authorized = AsyncMock(return_value=True)
                            client.get_me = AsyncMock(return_value=Mock(first_name="A", last_name="B", id=1))
                            fake_client.return_value = client
                            with patch.object(self.engine_module, "register_userbot_handlers", create=True):
                                with patch("helper_bot.register_userbot_handlers", Mock(), create=True):
                                    asyncio.run(engine.start())
        self.assertIsNone(captured.get("connection_retries"), "connection_retries phải là None để thử vô hạn")

    def test_helper_bot_client_retries_forever(self):
        import inspect

        source = inspect.getsource(self.helper.run_standalone_bot)
        self.assertIn(
            'TelegramClient("helper_bot_session", api_id, api_hash, connection_retries=None)',
            source,
            "Helper Bot cũng phải thử nối lại vô hạn, không chỉ userbot",
        )


@unittest.skipUnless(HAS_DEPENDENCIES, "Install requirements.txt to test reconnect")
class EngineReconnectTests(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        import profile_engine
        self.module = profile_engine
        self.engine = profile_engine.ProfileEngine()
        fake_state = Mock(last_error="", is_running=True)
        fake_state.config = {}
        patcher = patch.object(self.module, "state", fake_state)
        self.state = patcher.start()
        self.addCleanup(patcher.stop)

    def test_connected_client_is_left_alone(self):
        client = Mock()
        client.is_connected.return_value = True
        self.engine.user_client = client

        async def run():
            return await self.engine._ensure_connected()

        self.assertTrue(asyncio.run(run()))
        client.connect.assert_not_called()

    def test_dead_client_is_reconnected(self):
        client = Mock()
        # connect() của Telethon trả None, không phải True: test phải mô phỏng đúng.
        client.connect = AsyncMock(return_value=None)
        client.is_connected.side_effect = [False, True]
        client.is_user_authorized = AsyncMock(return_value=True)
        self.engine.user_client = client

        async def run():
            return await self.engine._ensure_connected()

        self.assertTrue(asyncio.run(run()))
        client.connect.assert_awaited_once()
        self.assertFalse(self.engine._reconnecting)

    def test_silent_connect_failure_is_reported(self):
        # connect() không ném lỗi nhưng vẫn không kết nối được: không được coi là thành công.
        client = Mock()
        client.connect = AsyncMock(return_value=None)
        client.is_connected.return_value = False
        self.engine.user_client = client

        async def run():
            return await self.engine._ensure_connected()

        self.assertFalse(asyncio.run(run()))

    def test_expired_session_stops_the_loop(self):
        client = Mock()
        client.connect = AsyncMock(return_value=None)
        client.is_connected.side_effect = [False, True]
        client.is_user_authorized = AsyncMock(return_value=False)
        self.engine.user_client = client
        self.engine.is_running = True

        async def run():
            return await self.engine._ensure_connected()

        self.assertFalse(asyncio.run(run()))
        self.assertFalse(self.engine.is_running)

    def test_failed_reconnect_does_not_raise(self):
        client = Mock()
        client.is_connected.return_value = False
        client.connect = AsyncMock(side_effect=OSError("network down"))
        self.engine.user_client = client
        async def run():
            return await self.engine._ensure_connected()

        self.assertFalse(asyncio.run(run()))
        self.assertFalse(self.engine._reconnecting)

    def test_reconnect_timeout_does_not_hang_the_loop(self):
        client = Mock()
        client.is_connected.return_value = False
        client.connect = AsyncMock(side_effect=asyncio.TimeoutError)
        self.engine.user_client = client

        async def run():
            return await self.engine._ensure_connected()

        self.assertFalse(asyncio.run(run()))


if __name__ == "__main__":
    unittest.main()
