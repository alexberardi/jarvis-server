"""A doorbell camera package as camera-link D7 has them: watch_events() yields a press, motion
twice in a row (the second is coalesced), a person and a second press, then stays up."""
import asyncio

from jarvis_command_sdk import (CameraCapabilities, CameraEvent, DeviceControlResult, DiscoveredDevice,
                                IJarvisCamera, IJarvisDeviceProtocol)

ENTITY = "camera.door_test_0"


class Door(IJarvisDeviceProtocol, IJarvisCamera):
    protocol_name = "door"
    supported_domains = ["camera"]

    def camera_capabilities(self, device):
        return CameraCapabilities(doorbell=True, events={CameraEvent.RING, CameraEvent.MOTION})

    async def discover(self, timeout=5.0):
        return [DiscoveredDevice(name="Test door", domain="camera", manufacturer="Test", model="D",
                                 protocol="door", entity_id=ENTITY)]

    async def control(self, ip, action, data=None, **kwargs):
        return DeviceControlResult(success=False, entity_id="", action=action)

    async def get_state(self, ip, **kwargs):
        return None

    async def get_snapshot(self, device):
        return b"\xff\xd8" + device.cloud_id.encode()

    async def watch_events(self):
        yield CameraEvent(entity_id=ENTITY, kind=CameraEvent.RING)
        yield CameraEvent(entity_id=ENTITY, kind=CameraEvent.MOTION)
        yield CameraEvent(entity_id=ENTITY, kind=CameraEvent.MOTION)
        yield CameraEvent(entity_id=ENTITY, kind=CameraEvent.PERSON, detail={"zone": "porch"})
        yield CameraEvent(entity_id=ENTITY, kind=CameraEvent.RING)
        await asyncio.Event().wait()
