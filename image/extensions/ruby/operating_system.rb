# RubyGems loads this file at every start, as rubygems/defaults/operating_system.rb: the place it keeps for a
# distribution's defaults. In an emu session it sends gem and Bundler to emu's read-only registry proxy, whose address
# is in EMU_REGISTRY_URL. Bundler's mirror takes the place of https://rubygems.org alone and leaves Gemfile.lock as it
# is; Bundler asks any other source of a Gemfile directly.
proxy = ENV["EMU_REGISTRY_URL"].to_s
unless proxy.empty?
  source = "#{proxy}/rubygems/"
  ENV["BUNDLE_MIRROR__HTTPS://RUBYGEMS__ORG/"] ||= source
  Gem.define_singleton_method(:default_sources) { [source] }
end
