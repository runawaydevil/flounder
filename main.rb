require 'sinatra/base'
require 'sqlite3'
require 'bcrypt'
require 'rack/session'
require 'rack/attack'
require 'active_support/all'
require './gemtext'
require './gemini'
require "prometheus/middleware/collector"
require "prometheus/middleware/exporter"

include BCrypt

flounder = Sinatra.new {
  # TODO split out and share between gemini 
db = SQLite3::Database.new "flounder.db"
db.results_as_hash = true
set :server_settings, :timeout => 5
set :logging, true
start_time = Time.now
if settings.development? then
  db.trace do |sql|
      puts "Executing SQL: #{sql}"
  end
end
host = "localhost:4567"

db.execute_batch <<SQL 
create table if not exists user (
id integer primary key,
username text not null unique,
email text not null,
password_hash text not null,
reference text not null default "",
active boolean not null default false,
created integer default current_timestamp,
updated integer default current_timestamp,
domain text not null default ""
);

create table if not exists file (
id integer primary key,
authorid integer not null,
name text not null,
content text,
created datetime default current_timestamp,
updated datetime default current_timestamp
);

create table if not exists invite (
key text not null,
created datetime default current_timestamp
);

create table if not exists config (
key text unique,
value text
);
create index if not exists fnidx on file(name);
create index if not exists unidx on user(username);

pragma journal_mode = wal;
pragma busy_timeout = 5000;
pragma synchronous = normal;
pragma cache_size = 1000000000;
pragma temp_store = memory;
SQL

db.execute("insert or ignore into config(key, value) values(?,?)", 
                       ["session_key", (0...64).map { ('a'..'z').to_a[rand(26)] }.join])

use Prometheus::Middleware::Collector
use Prometheus::Middleware::Exporter
use Rack::Session::Cookie,
  :domain => @host,
  :path => '/',
  :expire_after => 3600*24*365,
  :secret => db.get_first_row("select value from config where key='session_key'")["value"]



use Rack::Attack
Rack::Attack.cache.store = ActiveSupport::Cache::MemoryStore.new
Rack::Attack.throttle("requests by ip", limit: 10, period: 1) do |request|
    request.ip
end

Rack::Attack.throttle("post actions by user", limit: 10, period: 60) do |request|
  if request.post? then 
      request.session[:uid]
  end
end


before do
  @me = db.get_first_row("select * from user where id = ?", session[:uid])
  if @me then
    @me["password_hash"] = "" 
    # whatever!
    @me["active"] = @me["active"] == 1
  else 
    @me = {} 
  end
  @flash = session[:flash]
  @version = "v0.1.1"
  @start_time = start_time
  @host=host
  # block all mutations for inactive users
  
  if (request.request_method != "GET") and @me["id"] and not @me["active"] then
    error 401
  end
end

after do 
  session.delete(:flash)
end

helpers do
  def csrf_tag
    "<input type='hidden' name='authenticity_token' value='#{session[:csrf]}' />"
  end
  def error_page(code, message)
    @status = code
    @message = message
    status code
    erb :error
  end

end

error do
  error_page(500, "unexpected error")
end

# serve content
# regex should be "not equal to host"
get '*', :host_name => /\.#{@host}/ do
  # TODO handle custom domains
  path = request.path_info.delete_prefix("/").strip()
  if File.extname(path) == "" then
    if path != "" and !path.ends_with?("/") then
      path += "/"
    end
    path += "index.gmi" 
  end
  uid = db.get_first_value("select id from user where username = ?", request.host.split(".")[0].encode("UTF-8"))
  if not uid then
    status 404
    @content = "User not found!"
  end
  @content = db.get_first_value("select content from file where name = ? and authorid = ?", [path.to_s.encode("UTF-8"), uid])
  if not @content then
    status 404
    @content = "Page not found!"
  end
  if params["raw"] then
    content_type "text/gemini"
    @content
  else
    @gem_url = "gemini" + request.url.delete_prefix("https").delete_prefix("http")
    erb :page
  end
end

get '/' do
  @user_files = db.execute "select username as author_name, max(file.updated) as updated, file.name from file left join user on file.authorid = user.id group by 1 order by 2 desc limit 100"
  # hack
  if not @user_files[0]["updated"] then
    @user_files = []
  end
  erb :index
end

get '/my_site' do
  @files = db.execute "select name,file.id from file join user on file.authorid = user.id where file.authorid = ?", @me["id"]
  erb :mysite
end

get '/admin' do
  @users = db.execute "select * from user;"
  erb :admin
end

get '/me' do
  erb :me
end

post '/me' do
  p = request.params
  if invalid_uname(p["username"]) || invalid_pw(p["domain"]) || invalid_email(p["email"]) then
    @error = "invalid username, domain, or email"
    status 400
  else
    db.execute("update user set username = ?, email = ?, domain = ? where id = ?", 
             [p["username"], p["email"], p["domain"], @me["id"]])
  end
  erb :me
end

get '/reset-password' do
  erb :reset_password
end

post '/reset-password' do
  p = params
   pass = db.get_first_value("select password_hash from user where id = ?", @me["id"])
  if Password.new(pass) != params["curr_password"] then
    @error = "current password is incorrect"
    status 401
    erb :reset_password
  elsif invalid_pw(p["password"]) || p["password"] != p["password2"] then
    @error = "password is invalid or doesn't match"
    status 400
    erb :reset_password
  else
    db.execute("update user set password_hash = ? where id = ?", [Password.create(p["password"]), @me["id"]])
    redirect to '/me'
  end
end

post '/admin/reset-password' do
  # TODO temp pw gets logged
  new_pass = (0...16).map { ('a'..'z').to_a[rand(26)] }.join
  db.execute("update user set password_hash = ? where id = ?", [Password.create(new_pass), params["id"]])
  redirect to '/echo?pw=' + new_pass
end

post '/admin/delete-user' do
  db.execute "delete from user where id = ?", params["id"]
  db.execute "delete from file where authorid = ?", params["id"]
  redirect to '/admin'
end

post '/admin/activate-user' do
  db.execute "update user set active = true where id = ?", params["id"]
  redirect to '/admin'
end
# Auth

get '/register' do
  erb :register
end

# assume all form fields are in a global namespace. because why not
def invalid_uname(s)
  s == "" || s.length > 16 || s !~ /^[a-z0-9\-]+$/
end

def invalid_pw(s)
  s == "12345678" || s.length < 8
end

def invalid_email(s)
  s.length > 320 || !s.include?("@")
end

def invalid_domain(s)
  s.length > 128
end

post '/register' do 
  @title = "Register"
  p = params
  if invalid_uname(p["username"]) || invalid_pw(p["password"]) || invalid_email(p["email"]) || p["reference"].length > 1000 then
    error 400
  end
  key = db.get_first_value("delete from invite where key = ? returning key", p["key"]) == 1
  active = key || p["username"] == "alex" ? 1 : 0
  if p["password"] != p["password2"] then
    error 400
  else
    id = db.get_first_value("insert into user(username, email, password_hash, reference, active)
    values (?,?,?,?,?) returning id",
    [
      p["username"], 
      p["email"],
      Password.create(p["password"]),
      p["reference"],
      active
    ])
    session[:uid] = id
  end
  redirect to "/"
end

get '/login' do
  erb :login
end

get '/about' do
  @user_count = db.get_first_value("select count(1) as ct from user")
  @file_count= db.get_first_value("select count(1) as ct from file")
  erb :about
end


post '/login' do
  username = params["username"]
  u = db.get_first_row("select id,username,password_hash from user where username = ?", username)
  if !u then 
    @error = "User '#{username}' does not exist"
    status 400
  elsif Password.new(u["password_hash"]) != params["password"] then
    @error = "Invalid Password"
    status 401
  else
    session[:uid] = u["id"]
    redirect to '/'
  end
  erb :login
end

get '/logout' do session.destroy; redirect to '/' end

get '/edit/*' do |path| 
  if invalid_filename(path) then
    status 400
    @error = "invalid file extension. Text files should end with .gmi or .txt"
  end
  @file = db.get_first_row("select name,content,id from file where name = ? and authorid = ?", [path, @me["id"]])
  if not @file then
    @file = {
      "name" => path,
      "content" => "my text here",
    }
  end
  erb :edit_file
end

post '/file/:id/delete' do |fileid|
  db.execute("delete from file where id = ?", fileid)
  redirect to '/my_site'
end
def invalid_filename(s)
  ext = File.extname(s)
  ok=[".plan", ".gmi", ".txt", ".jpg", ".jpeg", ".gif", ".png", ".svg",
  ".webp", ".midi", ".json", ".csv", ".gemini", ".mp3", ".css", ".ttf",
  ".otf", ".woff", ".woff2"]
  s.length > 64 || !ok.map{ext == _1}.any?
end

def invalid_content(s)
  s.bytesize > 1_000_000 
end

post '/file/:id/update' do |fileid|
  p = params
  if invalid_filename(p["filename"]) || invalid_content(p["content"]) then
    status 400
  else 
    db.execute("update file set name = ?, content = ? where id = ?", 
               [p["filename"], p["content"], fileid])
    session[:flash] = "saved"
  end
  redirect to '/edit/' + p["filename"]
end

post '/new-file' do 
  p = request.params
  if invalid_filename(p["filename"]) || invalid_content(p["content"])
    status 400
  else
    db.execute("insert into file(authorid, name, content) values(?,?,?)",
               [@me["id"], p["filename"], p["content"]])
    session[:flash] = "saved"
  end
  redirect to '/edit/' + p["filename"]
end

get '/u/:user' do |user|
  @user = db.get_first_row "select id,username,user.created from user where username = ?", user
  @user_files = db.execute "select name,file.updated,authorid, user.username as author from file join user on file.authorid = user.id where user.id = ?", @user["id"]
  erb :user
end

get '/all-users' do
  @users = db.execute "select username from user"
  erb :all_users
end

get '/search' do
  @q = request.params["q"]
  @files = db.execute "select name,file.updated,authorid, user.username as author from file join user on file.authorid = user.id where content like '%'||?||'%' order by 2 desc", @q
  erb :search
end

def timeago(s)
  d = Time.now.utc.to_i - Time.parse(s + "UTC").utc.to_i
  solaryear = 31556926
  amount = 0
  if d < 60
    amount = d
    metric = "s"
  elsif d < 3600
    amount = (d / 60)
    metric = "m"
  elsif d < 86400
    amount = (d / 3600)
    metric = "h"
  elsif d < solaryear 
    amount = (d / 86400)
    metric = "d"
  else
    amount = (d / solaryear)
    metric = "y"
  end
  "#{amount}#{metric}"
end
}

Thread.new do FlounderGmi.run! end
flounder.run!
