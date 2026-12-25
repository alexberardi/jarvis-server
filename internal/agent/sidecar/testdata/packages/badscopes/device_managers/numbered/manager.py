"""A manager whose scopes are not a list at all."""

from jarvis_command_sdk import IJarvisDeviceManager
from jarvis_command_sdk.authentication import AuthenticationConfig


class Numbered(IJarvisDeviceManager):
    name = "numbered"
    friendly_name = "Numbered"
    can_edit_devices = False
    authentication = AuthenticationConfig(type="oauth", provider="microsoft", scopes=5)

    async def collect_devices(self) -> list:
        return []
