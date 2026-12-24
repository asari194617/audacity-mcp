cask "audacity-tools" do
  version "0.5.0"
  sha256 "d50130c09a43994df39bb670b15faea5201068238998c5d225742e84638b9a4c"

  url "https://github.com/asari194617/audacity-tools/releases/download/v#{version}/audacity-tools-macos-universal.tar.gz"
  name "Audacity Tools"
  desc "CLI and local MCP server for headless audio and Audacity project processing"
  homepage "https://github.com/asari194617/audacity-tools"

  depends_on macos: :ventura

  binary "audacity-cli"
  binary "audacity-mcp"
end
