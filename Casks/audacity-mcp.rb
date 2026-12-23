cask "audacity-mcp" do
  version "0.4.0"
  sha256 "fc5e3e8948d647cf2d92cf7d8870c4fdf98bf0b4dac87c3e4a03983db38ba587"

  url "https://github.com/asari194617/audacity-mcp/releases/download/v#{version}/audacity-mcp-macos-universal.tar.gz"
  name "Audacity MCP"
  desc "CLI and local MCP server for headless audio processing and Audacity control"
  homepage "https://github.com/asari194617/audacity-mcp"

  depends_on macos: :ventura

  binary "audacity-desktop-mcp"
end
