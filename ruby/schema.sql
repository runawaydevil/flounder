create table if not exists users (
  id integer primary key,
  username text not null unique,
  email text not null unique,
  password_hash text not null,
  reference text not null default "",
  active boolean not null default false,
  admin boolean not null default false,
  created_at integer default current_timestamp,
  domain text not null default "",
  domain_enabled boolean not null default false
  )
;

create table if not exists ufiles (
  id integer primary key,
  authorid integer not null,
  filename text not null,
  content text,
  created datetime default current_timestamp,
  updated datetime default current_timestamp
  );
