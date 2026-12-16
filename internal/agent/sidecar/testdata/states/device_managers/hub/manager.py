"""A device manager whose backend pushes changes (CHART-TILES.md C17): watch_states() yields two
ids, something that isn't one (skipped), a third id, then stays up."""
import asyncio

from jarvis_command_sdk import IJarvisDeviceManager


class Hub(IJarvisDeviceManager):
    name = "hub"
    friendly_name = "Hub"
    description = "A test hub"
    can_edit_devices = False

    async def collect_devices(self):
        return []

    async def watch_states(self):
        yield "sensor.bedroom"
        yield "light.kitchen"
        yield 42
        yield "sensor.outside"
        await asyncio.Event().wait()
