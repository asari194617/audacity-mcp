import argparse
import json
import sys
from collections.abc import Sequence
from dataclasses import asdict

from .backend import AudacityError
from .controller import Controller
from .macos import load_backend
from .server import create_server


def main(argv: Sequence[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Control the running Audacity 4 app on macOS.")
    commands = parser.add_subparsers(dest="command", required=True)

    status = commands.add_parser(
        "status", help="Report the version, process and Accessibility access."
    )
    status.add_argument(
        "--request-access", action="store_true", help="Ask macOS to show its Accessibility prompt."
    )
    menu = commands.add_parser("menu", help="List the top-level menus or one menu path.")
    menu.add_argument("path", nargs="*", metavar="TITLE", help="Exact localized menu titles.")
    invoke = commands.add_parser("invoke", help="Dispatch an enabled menu command.")
    invoke.add_argument("path", nargs="+", metavar="TITLE", help="Exact localized menu titles.")
    invoke.add_argument(
        "--expect-window", metavar="TITLE", help="Require this focused window title."
    )
    serve = commands.add_parser("serve", help="Start the local MCP server over stdio.")
    serve.add_argument(
        "--enable-writes",
        action="store_true",
        help="Expose the tool that invokes Audacity commands.",
    )
    args = parser.parse_args(argv)

    try:
        controller = Controller(load_backend())
        if args.command == "serve":
            create_server(controller, enable_writes=args.enable_writes).run(transport="stdio")
            return 0
        if args.command == "status":
            result = controller.status(request_access=args.request_access)
        elif args.command == "menu":
            result = controller.menu(args.path)
        else:
            result = controller.invoke(args.path, expected_window=args.expect_window)
        print(json.dumps(asdict(result), ensure_ascii=False, indent=2))
    except AudacityError as error:
        print(f"audacity-desktop-mcp: {error}", file=sys.stderr)
        return 1
    return 0
