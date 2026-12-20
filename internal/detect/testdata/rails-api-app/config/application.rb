require_relative "boot"

require "rails"
require "active_record/railtie"
require "action_controller/railtie"

module RailsApiApp
  class Application < Rails::Application
    config.load_defaults 8.1
    config.api_only = true
  end
end
