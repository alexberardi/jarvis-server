"""An add-on with its own OAuth (A15): the page's browser runs PKCE and seals the code to the node,
which exchanges it at JUKEBOX_TOKEN_URL and hands the tokens to store_auth_values as the person.
With JUKEBOX_MODE "secret" its provider needs a client secret, so only the phone app can sign in."""

import os

from jarvis_command_sdk import CommandResponse, IJarvisCommand, JarvisSecret, JarvisStorage
from jarvis_command_sdk.authentication import AuthenticationConfig
from jarvis_command_sdk.command import CommandExample

_storage = JarvisStorage("jukebox")


class JukeboxCommand(IJarvisCommand):
    command_name = "jukebox"
    description = "Play the jukebox."
    parameters: list = []
    keywords: list = []

    @property
    def required_secrets(self) -> list:
        return [JarvisSecret("JUKEBOX_MODE", "Mode", "user", "string", is_sensitive=False, required=False),
                JarvisSecret("JUKEBOX_REFRESH_TOKEN", "Refresh token (managed automatically)", "user", "string")]

    @property
    def authentication(self):
        secret = _storage.get_secret("JUKEBOX_MODE", scope="user") == "secret"
        return AuthenticationConfig(type="oauth", provider="jukebox", friendly_name="Jukebox", client_id="jb-client",
                                    keys=["access_token", "refresh_token"],
                                    authorize_url="https://jukebox.example/authorize",
                                    exchange_url=os.environ.get("JUKEBOX_TOKEN_URL", "https://jukebox.example/token"), scopes=["play"],
                                    supports_pkce=True, client_secret="shh" if secret else None,
                                    requires_background_refresh=True, refresh_token_secret_key="JUKEBOX_REFRESH_TOKEN")

    def store_auth_values(self, values: dict) -> None:
        _storage.set_secret("JUKEBOX_REFRESH_TOKEN", values["refresh_token"], scope="user")

    def generate_prompt_examples(self):
        return [CommandExample(voice_command="play the jukebox", expected_parameters={}, is_primary=True)]

    generate_adapter_examples = generate_prompt_examples

    def run(self, request_info, **kwargs) -> CommandResponse:
        return CommandResponse(context_data={}, success=True)
