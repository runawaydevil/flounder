require 'sinatra'
require 'sqlite3'
require 'bcrypt'
require 'sequel'
require 'warden'
require 'rack/session'
include BCrypt

DB = Sequel.connect("sqlite://flounder.db")
class User < Sequel::Model; end
class UFile < Sequel::Model(DB[:files]); end

class AuthMiddleware
  def initialize(app) @app = app end
  def call(env) 
    request = Rack::Request.new(env)
    u = User.find(id: request.session[:uid])
    u.password_hash = "" if u
    env[:user] = u
    @app.call(env)
  end
end

class Flounder < Sinatra::Base
users = DB[:users]

use Rack::Session::Cookie,
# :domain => 'localhost:4567', TODO
:path => '/',
:expire_after => 3600*24*365,
# TODO
:secret => 'asdfasdfaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa123123213213123213213213aaa'
use AuthMiddleware

before do
  @user = env[:user]
  @flash = session[:flash]
  @version = "v0.1.1"
end

get '/' do
  @user_files = DB.fetch "select username, max(files.updated) from files join users on files.authorid = users.id"
  @users = User.all
  erb :index
end

get '/updates' do
end

get '/my_site' do
  @files = DB.fetch "select filename from files join users on files.authorid = users.id where users.id = ?", @user.id
  erb :mysite
end

get '/admin' do
  @users = User.all
  erb :admin
end

get '/me' do
  erb :me
end

get '/archive' do
end

get '/reset-password' do
end

post '/reset-password' do
end

post '/delete-user' do
end

post '/activate-user' do
  DB.execute "update user set active = true where id = ?", params["id"]
end
# Auth

get '/register' do
  @title = "Register"
  erb :register
end

post '/register' do 
  @title = "Register"
  p = request.params
  # Valid username TODO
  # Valid password TODO
  if p["password"] != p["password2"] then
    status 400
  else
    users.insert(
      username: p["username"],
      email: p["email"],
      password_hash: Password.create(p["password"]),
      reference: p["reference"])
  end
  redirect to "/"
end

get '/login' do
  @title = "Login"
  erb :login
end

post '/login' do
  @title = "Login"
  username = params["username"]
  u = User.find(username: username) || User.find(email: username)
  if !u then 
    @error = "User '#{username}' does not exist"
    status 400
  elsif Password.new(u.password_hash) != params["password"] then
    @error = "Invalid Password"
    status 401
  else
    session[:uid] = u.id
    redirect to '/'
  end
  erb :login
end

get '/logout' do session.destroy; redirect to '/' end

get '/edit/:file' do |path| 
  @content = DB.fetch("select content from files where filename = ?", path).first
  @filename = path
  erb :edit_file
end

post '/save-file/:file' do |path| 
  DB.execute "update files set content = ? where filename = ?", params["content"], path
  redirect to '/edit/' + path
end

get '/updates/:user' do |user|
  @files = DB.run "select updated, filename from file where user = ?", user
  erb :updates
end

get '/', :host_name => "test.flounder.online" do
  path = ""
  page_content = DB.run "select content from file where filename = ?", path
  erb :page
end

end

Flounder.run!
