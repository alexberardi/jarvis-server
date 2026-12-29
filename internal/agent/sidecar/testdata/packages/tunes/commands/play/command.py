"""An installed package's command that plays as whoever asked: their Microsoft token, or the home's."""

import asyncio
from typing import List

from jarvis_command_sdk import CommandResponse, IJarvisCommand, JarvisParameter
from jarvis_command_sdk.authentication import AuthenticationConfig
from jarvis_command_sdk.command import CommandExample
from jarvis_command_sdk.oauth import get_access_token, get_access_token_info


class Play(IJarvisCommand):
    @property
    def command_name(self) -> str:
        return "tunes_play"

    @property
    def description(self) -> str:
        return "Play music on the asker's account."

    @property
    def parameters(self) -> List[JarvisParameter]:
        return []

    @property
    def required_secrets(self) -> list:
        return []

    @property
    def keywords(self) -> List[str]:
        return ["play"]

    @property
    def authentication(self) -> AuthenticationConfig:
        # SDK 0.36.0 shares only Google and Microsoft, so the provider names itself here.
        return AuthenticationConfig(type="oauth", provider="microsoft", friendly_name="Microsoft", client_id="tunes",
                                    scopes=["user-modify-playback-state", "user-read-playback-state"])

    def generate_prompt_examples(self) -> List[CommandExample]:
        return [CommandExample(voice_command="play", expected_parameters={}, is_primary=True)]

    def generate_adapter_examples(self) -> List[CommandExample]:
        return self.generate_prompt_examples()

    def run(self, request_info, **kwargs) -> CommandResponse:
        if kwargs.get("both"):
            async def both():
                return await asyncio.gather(*(asyncio.to_thread(get_access_token_info, p) for p in ("microsoft", "google")))

            microsoft, google = asyncio.run(both())
            return CommandResponse.success_response(context_data={"microsoft": microsoft, "google": google},
                                                    wait_for_input=False)
        info = get_access_token_info("microsoft")
        return CommandResponse.success_response(context_data={"info": info, "token": get_access_token("microsoft")},
                                                wait_for_input=False)
