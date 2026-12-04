"""An IJarvisCommand that takes its settings as run(..., *, secrets), as OpenWeather does."""

from typing import List

from jarvis_command_sdk import CommandResponse, IJarvisCommand, JarvisParameter, JarvisSecret
from jarvis_command_sdk.command import CommandExample


class KeyedCommand(IJarvisCommand):
    @property
    def command_name(self) -> str:
        return "keyed"

    @property
    def description(self) -> str:
        return "Report the configured API key and the caller's nickname from the secrets argument."

    @property
    def parameters(self) -> List[JarvisParameter]:
        return []

    @property
    def required_secrets(self) -> list:
        return [
            JarvisSecret("KEYED_API_KEY", "The service's API key", "integration", "string"),
            JarvisSecret("NICKNAME", "What to call you", "user", "string", required=False, is_sensitive=False),
        ]

    @property
    def keywords(self) -> List[str]:
        return ["keyed"]

    def generate_prompt_examples(self) -> List[CommandExample]:
        return [CommandExample(voice_command="what's my key", expected_parameters={}, is_primary=True)]

    def generate_adapter_examples(self) -> List[CommandExample]:
        return self.generate_prompt_examples()

    def run(self, request_info, *, secrets: dict, **kwargs) -> CommandResponse:
        return CommandResponse(
            context_data={"api_key": secrets.get("KEYED_API_KEY"), "nickname": secrets.get("NICKNAME")},
            success=True,
        )
