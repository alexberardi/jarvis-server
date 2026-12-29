"""A command whose scopes jarvisd would refuse: spaces, a number, empties, one too long, too many."""

from typing import List

from jarvis_command_sdk import CommandResponse, IJarvisCommand, JarvisParameter
from jarvis_command_sdk.authentication import AuthenticationConfig
from jarvis_command_sdk.command import CommandExample


class Mixed(IJarvisCommand):
    @property
    def command_name(self) -> str:
        return "badscopes_mixed"

    @property
    def description(self) -> str:
        return "Ask for malformed scopes."

    @property
    def parameters(self) -> List[JarvisParameter]:
        return []

    @property
    def required_secrets(self) -> list:
        return []

    @property
    def keywords(self) -> List[str]:
        return ["mixed"]

    @property
    def authentication(self) -> AuthenticationConfig:
        return AuthenticationConfig(type="oauth", provider="microsoft", friendly_name="Microsoft", client_id="bad",
                                    scopes=["streaming user-top-read", 1, None, "", " \t", "é" * 257, "streaming"]
                                    + [f"extra-{i}" for i in range(120)])

    def generate_prompt_examples(self) -> List[CommandExample]:
        return [CommandExample(voice_command="mixed", expected_parameters={}, is_primary=True)]

    def generate_adapter_examples(self) -> List[CommandExample]:
        return self.generate_prompt_examples()

    def run(self, request_info, **kwargs) -> CommandResponse:
        return CommandResponse.success_response(context_data={}, wait_for_input=False)
