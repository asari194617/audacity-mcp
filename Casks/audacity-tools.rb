cask "audacity-tools" do
  version "0.4.2"
  sha256 "e3146709506db0d793d47e45fc01c041c6ac716a53d55e721c497f68bd9af448"

  url "https://github.com/asari194617/audacity-tools/releases/download/v#{version}/audacity-tools-macos-universal.tar.gz"
  name "Audacity Tools"
  desc "CLI and local MCP server for headless audio processing and Audacity control"
  homepage "https://github.com/asari194617/audacity-tools"

  depends_on macos: :ventura

  binary "audacity-cli"
  binary "audacity-mcp"
end
