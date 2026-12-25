"""A device manager behind the asker's Microsoft sign-in."""

from jarvis_command_sdk import IJarvisDeviceManager
from jarvis_command_sdk.authentication import AuthenticationConfig


class Office(IJarvisDeviceManager):
    name = "office"
    friendly_name = "Office"
    can_edit_devices = False
    authentication = AuthenticationConfig(type="oauth", provider="microsoft", scopes=["Device.Read"])

    async def collect_devices(self) -> list:
        return []
