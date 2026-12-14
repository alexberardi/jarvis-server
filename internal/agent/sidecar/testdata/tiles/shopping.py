"""Board-tile fixtures: a command offering a personal list tile (docs/PACKAGE-TILES.md)."""

from typing import List

from jarvis_command_sdk import (BoardTile, CommandResponse, IJarvisCommand, JarvisParameter, ListTile, TileButton,
                                TileNotice, TileRow, callback)
from jarvis_command_sdk.command import CommandExample
from jarvis_command_sdk.context import get_current_user_id


class ShoppingCommand(IJarvisCommand):
    @property
    def command_name(self) -> str:
        return "shopping"

    @property
    def description(self) -> str:
        return "shopping fixture"

    @property
    def parameters(self) -> List[JarvisParameter]:
        return []

    @property
    def required_secrets(self) -> list:
        return []

    @property
    def keywords(self) -> List[str]:
        return ["shopping"]

    def generate_prompt_examples(self) -> List[CommandExample]:
        return [CommandExample(voice_command="shopping", expected_parameters={}, is_primary=True)]

    def generate_adapter_examples(self) -> List[CommandExample]:
        return self.generate_prompt_examples()

    def run(self, request_info, **kwargs) -> CommandResponse:
        return CommandResponse(context_data={}, success=True)

    @property
    def board_tiles(self):
        return [BoardTile(id="items", title="Shopping list", shape="list", scope="personal",
                          params=[JarvisParameter("list_name", "string", enum_values=["Groceries", "Hardware"],
                                                  default="Groceries")])]

    def tile_data(self, tile_id, params, request_info):
        uid = get_current_user_id()
        if uid is None or uid != request_info.user_id:
            return TileNotice("Connect your list")
        if params["list_name"] == "Hardware":
            raise RuntimeError("the hardware list is offline")
        return ListTile(rows=[TileRow(f"milk for {uid}")],
                        buttons=[TileButton(id="add", label="Add eggs", callback="add_item", data={"item": "eggs"})])

    @callback("add_item")
    def add_item(self, data, request_info):
        return CommandResponse(context_data={}, success=True)
