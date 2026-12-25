cask "audacity-tools" do
  version "0.6.0"
  sha256 "82c9fd1f60dbb2f790fb624ff54d9b443ae89f455f905b6d9491c04ccb324d32"

  url "https://github.com/asari194617/audacity-tools/releases/download/v#{version}/audacity-tools-macos-universal.tar.gz"
  name "Audacity Tools"
  desc "CLI and local MCP server for headless audio and Audacity project processing"
  homepage "https://github.com/asari194617/audacity-tools"

  depends_on macos: :ventura

  binary "audacity-cli"
  binary "audacity-mcp"
end
