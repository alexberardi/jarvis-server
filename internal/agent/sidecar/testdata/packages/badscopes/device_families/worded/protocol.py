"""A family whose scopes are one string, not a list."""

from jarvis_command_sdk import DeviceControlResult, IJarvisDeviceProtocol
from jarvis_command_sdk.authentication import AuthenticationConfig


class Worded(IJarvisDeviceProtocol):
    protocol_name = "worded"
    supported_domains = ["light"]
    authentication = AuthenticationConfig(type="oauth", provider="google", scopes="openid email")

    async def discover(self, timeout: float = 5.0) -> list:
        return []

    async def control(self, ip, action, data=None, **kwargs):
        return DeviceControlResult(success=True, entity_id="", action=action)

    async def get_state(self, ip, **kwargs):
        return None
