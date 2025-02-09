require 'gack'

# https://github.com/rawburt/gack
#
class App < Gack::Application
  route '/' do
    'Hello, World!'
  end
end

def foo 
  print "foo"
end
