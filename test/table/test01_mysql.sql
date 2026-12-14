CREATE TABLE `test01` (
  `pk` varbinary(2048) NOT NULL,
  `sk` varbinary(1024) NOT NULL,
  `item` json NOT NULL,
  `d` tinyint unsigned DEFAULT NULL,
  `v` bigint unsigned NOT NULL DEFAULT '1',
  `_ISBN` decimal(65,30) GENERATED ALWAYS AS (json_value(`item`, _utf8mb4'$."ISBN".N' returning decimal(65, 30))) STORED,
  PRIMARY KEY (`pk`,`sk`),
  KEY `d` (`d`),
  KEY `_ISBN` (`_ISBN`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin
