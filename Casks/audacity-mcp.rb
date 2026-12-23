cask "audacity-mcp" do
  version "0.4.1"
  sha256 "bb73cf89e84142dbb250b0f4bded083710302b05274d0786ed06da690baeab86"

  url "https://github.com/asari194617/audacity-mcp/releases/download/v#{version}/audacity-mcp-macos-universal.tar.gz"
  name "Audacity MCP"
  desc "CLI and local MCP server for headless audio processing and Audacity control"
  homepage "https://github.com/asari194617/audacity-mcp"

  depends_on macos: :ventura

  binary "audacity-desktop-mcp"
end
