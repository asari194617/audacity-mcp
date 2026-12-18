cask "audacity-mcp" do
  version "0.3.0"
  sha256 "c174f7e6039cf70fc10de372b815cf29f4db3c2779454360756965d162bc8b9c"

  url "https://github.com/asari194617/audacity-mcp/releases/download/v#{version}/audacity-mcp-macos-universal.tar.gz"
  name "Audacity MCP"
  desc "CLI and local MCP server for headless audio processing and Audacity control"
  homepage "https://github.com/asari194617/audacity-mcp"

  depends_on macos: :ventura

  binary "audacity-desktop-mcp"
end
