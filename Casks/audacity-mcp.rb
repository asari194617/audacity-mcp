cask "audacity-mcp" do
  version "0.2.0"
  sha256 "c3ff88d23e9bda1d5583fb5bf4414a74a41cac4fb1ef8e39272d2e96ef364332"

  url "https://github.com/asari194617/audacity-mcp/releases/download/v#{version}/audacity-mcp-macos-universal.tar.gz"
  name "Audacity MCP"
  desc "CLI and local MCP server for headless audio processing and Audacity control"
  homepage "https://github.com/asari194617/audacity-mcp"

  depends_on macos: :ventura

  binary "audacity-desktop-mcp"
end
