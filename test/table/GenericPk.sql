CREATE TABLE `GenericPk` (
	`pk` varbinary(2048) NOT NULL,
	`item` json NOT NULL,
	PRIMARY KEY (`pk`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
