"""Commands with sign-ins for user_auth: jukebox has its own OAuth app (declared once its client ID
is set, as Spotify's is) with a client secret that must never leave the node; gcal uses the shared
Google sign-in, which the phone signs in to under Accounts, not per command."""

from typing import List

from jarvis_command_sdk import CommandResponse, IJarvisCommand, JarvisParameter, JarvisStorage
from jarvis_command_sdk.authentication import AuthenticationConfig
from jarvis_command_sdk.command import CommandExample

_storage = JarvisStorage("jukebox")


class _Base(IJarvisCommand):
    @property
    def description(self) -> str:
        return "Test."

    @property
    def parameters(self) -> List[JarvisParameter]:
        return []

    @property
    def required_secrets(self) -> list:
        return []

    @property
    def keywords(self) -> List[str]:
        return [self.command_name]

    def generate_prompt_examples(self) -> List[CommandExample]:
        return [CommandExample(voice_command=self.command_name, expected_parameters={}, is_primary=True)]

    def generate_adapter_examples(self) -> List[CommandExample]:
        return self.generate_prompt_examples()

    def run(self, request_info, **kwargs) -> CommandResponse:
        return CommandResponse(context_data={}, success=True)


class JukeboxCommand(_Base):
    @property
    def command_name(self) -> str:
        return "jukebox"

    @property
    def authentication(self):
        client_id = _storage.get_secret("JUKEBOX_CLIENT_ID", scope="integration")
        if not client_id:
            return None
        return AuthenticationConfig(type="oauth", provider="jukebox", friendly_name="Jukebox", client_id=client_id,
                                    client_secret="s3cret", keys=["access_token"],
                                    authorize_url="https://jukebox.example/authorize",
                                    exchange_url="https://jukebox.example/token", supports_pkce=True)


class GcalCommand(_Base):
    @property
    def command_name(self) -> str:
        return "gcal"

    @property
    def authentication(self):
        return AuthenticationConfig(type="oauth", provider="google", scopes=["calendar"])
