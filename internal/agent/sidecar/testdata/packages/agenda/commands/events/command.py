"""A package command whose sign-in follows a user-scoped setting, as the calendar package's does:
it asks Google or Microsoft for scopes only once that user's AGENDA_TYPE names one."""

from typing import List

from jarvis_command_sdk import CommandResponse, IJarvisCommand, JarvisParameter, JarvisStorage
from jarvis_command_sdk.authentication import AuthenticationConfig
from jarvis_command_sdk.command import CommandExample

_storage = JarvisStorage("agenda_events")
_SCOPES = {"google": ["https://www.googleapis.com/auth/calendar.readonly"], "microsoft": ["Calendars.Read"]}


class Events(IJarvisCommand):
    @property
    def command_name(self) -> str:
        return "agenda_events"

    @property
    def description(self) -> str:
        return "Read the asker's calendar."

    @property
    def parameters(self) -> List[JarvisParameter]:
        return []

    @property
    def required_secrets(self) -> list:
        return []

    @property
    def keywords(self) -> List[str]:
        return ["calendar"]

    @property
    def authentication(self):
        kind = _storage.get_secret("AGENDA_TYPE", scope="user")
        if kind not in _SCOPES:
            return None
        return AuthenticationConfig(type="oauth", provider=kind, friendly_name=kind, client_id="agenda",
                                    scopes=_SCOPES[kind])

    def generate_prompt_examples(self) -> List[CommandExample]:
        return [CommandExample(voice_command="what's on today", expected_parameters={}, is_primary=True)]

    def generate_adapter_examples(self) -> List[CommandExample]:
        return self.generate_prompt_examples()

    def run(self, request_info, **kwargs) -> CommandResponse:
        return CommandResponse(context_data={}, success=True)
