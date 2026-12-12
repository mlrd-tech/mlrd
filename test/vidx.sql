DROP TABLE t1;

CREATE TABLE t1(
	pk varchar(255) not null,
	sk varchar(255) not null,
	item json not null,
	PRIMARY KEY (pk,sk),
	INDEX idx_x ( (JSON_VALUE(item, '$.x' RETURNING DOUBLE)) ),
	INDEX idx_y ((CAST(item->>"$.y" as CHAR(255)))) USING BTREE
);

insert into t1 values
	('a','b','{"x":1.1,"y":"1"}'),
	('a','c','{"x":2.2,"y":"2"}'),
	('a','d','{"x":3.3,"y":"3"}'),
	('a','e','{"x":4,"y":"4"}'),
	('b','b','{"x":4,"y":"5"}'),
	('c','b','{"x":5,"y":"6"}'),
	('d','b','{"x":6,"y":"6"}'),
	('e','b','{"x":7,"y":"7"}'),
	('f','b','{"x":7,"y":"8"}'),
	('g','b','{"x":8,"y":"9"}'),
	('r','b','{"x":9,"y":"0"}');


EXPLAIN SELECT item FROM t1 WHERE JSON_VALUE(item, '$.x' RETURNING DOUBLE) = 3.3;
