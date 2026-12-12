CREATE TABLE `Albums` (
	`pk` varbinary(2048) NOT NULL,
	`sk` varbinary(1024) NOT NULL,
	`item` json NOT NULL,
	PRIMARY KEY (`pk`,`sk`),
	KEY `idx_year` ((cast(json_unquote(json_extract(`item`,_utf8mb4'$.Year.N')) as float))) USING BTREE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
