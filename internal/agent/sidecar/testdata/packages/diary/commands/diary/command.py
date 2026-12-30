"""An add-on whose Secrets page has everything: a type its fields follow, a password, a picker of
real choices, a shared sign-in for one type, and a check that reads the person's entries."""

from jarvis_command_sdk import CommandResponse, IJarvisCommand, JarvisSecret, JarvisStorage, get_current_user_id
from jarvis_command_sdk.authentication import AuthenticationConfig
from jarvis_command_sdk.command import CommandExample
from jarvis_command_sdk.context_provider import ContextResult, checkin_items_operation, checkin_items_result

_storage = JarvisStorage("diary")


class DiaryCommand(IJarvisCommand):
    command_name = "diary"
    description = "Read the diary."
    parameters: list = []
    keywords: list = []
    setup_guide = "Make an app password first."

    def _get(self, key):
        return _storage.get_secret(key, scope="user")

    @property
    def required_secrets(self) -> list:
        out = [JarvisSecret("DIARY_TYPE", "Where it is", "user", "string", is_sensitive=False, enum_values=["cloud", "own"])]
        if self._get("DIARY_TYPE") == "own":
            out += [JarvisSecret("DIARY_PASSWORD", "App password", "user", "string", friendly_name="Password"),
                    JarvisSecret("DIARY_BOOK", "Which diary", "user", "string", is_sensitive=False)]
        return out

    @property
    def all_possible_secrets(self) -> list:
        return [JarvisSecret("DIARY_OLD", "Legacy", "user", "string")]

    @property
    def authentication(self):
        if self._get("DIARY_TYPE") == "own":
            return None
        return AuthenticationConfig(type="oauth", provider="google", scopes=["diary.read"])

    def setup_options(self, key):
        return ["Home", {"value": "w1", "label": "Work"}] if key == "DIARY_BOOK" else None

    @property
    def context_operations(self):
        return [checkin_items_operation("Entries")]

    def execute_context_operation(self, operation, params):
        password = self._get("DIARY_PASSWORD")
        if get_current_user_id() != 7 or password != "right-password":
            old = self._get("DIARY_OLD")  # a kept secret that isn't a setup field (a sign-in's token)
            return ContextResult.failed(f"The diary refused {password}" + (f" ({old})" if old else ""))
        return checkin_items_result([])

    def generate_prompt_examples(self):
        return [CommandExample(voice_command="what's in my diary", expected_parameters={}, is_primary=True)]

    generate_adapter_examples = generate_prompt_examples

    def run(self, request_info, **kwargs) -> CommandResponse:
        return CommandResponse(context_data={}, success=True)
