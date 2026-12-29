-- v0.7.0 中，同一个配置文件可为多个组件保存覆盖，未单独设置开关的组件默认启用。
INSERT INTO install VALUES ('demo',1,'local','demo',X'01',1,'plugin','','1','','',0);
INSERT INTO install VALUES ('other',2,'local','other',X'02',2,'agent','','1','','',0);
INSERT INTO profile (id,name,color,profile_seq) VALUES ('news','新闻','teal',1),('quiet','静音','blue',2);
INSERT INTO profile_plugin VALUES ('news','demo',0),('quiet','demo',0);
INSERT INTO profile_override VALUES ('news','demo','mode','"fast"'),('news','demo','old','{ "id": 9007199254740993 }'),('news','other','mode','"slow"');
UPDATE schema_version SET version=7;
