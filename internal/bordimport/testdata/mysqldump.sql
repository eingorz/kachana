/*M!999999\- enable the sandbox mode */ 
-- MariaDB dump 10.19  Distrib 10.11.18-MariaDB, for debian-linux-gnu (x86_64)
--
-- Host: localhost    Database: BORD
-- ------------------------------------------------------
-- Server version	10.11.18-MariaDB-ubu2204

/*!40101 SET @OLD_CHARACTER_SET_CLIENT=@@CHARACTER_SET_CLIENT */;
/*!40101 SET @OLD_CHARACTER_SET_RESULTS=@@CHARACTER_SET_RESULTS */;
/*!40101 SET @OLD_COLLATION_CONNECTION=@@COLLATION_CONNECTION */;
/*!40101 SET NAMES utf8mb4 */;
/*!40103 SET @OLD_TIME_ZONE=@@TIME_ZONE */;
/*!40103 SET TIME_ZONE='+00:00' */;
/*!40014 SET @OLD_UNIQUE_CHECKS=@@UNIQUE_CHECKS, UNIQUE_CHECKS=0 */;
/*!40014 SET @OLD_FOREIGN_KEY_CHECKS=@@FOREIGN_KEY_CHECKS, FOREIGN_KEY_CHECKS=0 */;
/*!40101 SET @OLD_SQL_MODE=@@SQL_MODE, SQL_MODE='NO_AUTO_VALUE_ON_ZERO' */;
/*!40111 SET @OLD_SQL_NOTES=@@SQL_NOTES, SQL_NOTES=0 */;

--
-- Table structure for table `boardcategories`
--

DROP TABLE IF EXISTS `boardcategories`;
/*!40101 SET @saved_cs_client     = @@character_set_client */;
/*!40101 SET character_set_client = utf8mb4 */;
CREATE TABLE `boardcategories` (
  `id` int(11) NOT NULL AUTO_INCREMENT,
  `categoryname` varchar(32) NOT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `categoryname` (`categoryname`)
) ENGINE=InnoDB AUTO_INCREMENT=3 DEFAULT CHARSET=utf16 COLLATE=utf16_czech_ci;
/*!40101 SET character_set_client = @saved_cs_client */;

--
-- Dumping data for table `boardcategories`
--

LOCK TABLES `boardcategories` WRITE;
/*!40000 ALTER TABLE `boardcategories` DISABLE KEYS */;
INSERT INTO `boardcategories` VALUES
(1,'Obecné'),
(2,'Věci & \"věci\"');
/*!40000 ALTER TABLE `boardcategories` ENABLE KEYS */;
UNLOCK TABLES;

--
-- Table structure for table `boards`
--

DROP TABLE IF EXISTS `boards`;
/*!40101 SET @saved_cs_client     = @@character_set_client */;
/*!40101 SET character_set_client = utf8mb4 */;
CREATE TABLE `boards` (
  `id` int(11) NOT NULL AUTO_INCREMENT,
  `shortname` varchar(6) NOT NULL,
  `longname` varchar(64) NOT NULL,
  `categoryid` int(11) NOT NULL,
  PRIMARY KEY (`id`),
  KEY `boardsboardcategories` (`categoryid`),
  CONSTRAINT `boardsboardcategories` FOREIGN KEY (`categoryid`) REFERENCES `boardcategories` (`id`)
) ENGINE=InnoDB AUTO_INCREMENT=3 DEFAULT CHARSET=utf16 COLLATE=utf16_czech_ci;
/*!40101 SET character_set_client = @saved_cs_client */;

--
-- Dumping data for table `boards`
--

LOCK TABLES `boards` WRITE;
/*!40000 ALTER TABLE `boards` DISABLE KEYS */;
INSERT INTO `boards` VALUES
(1,'b','Náhodné',1),
(2,'Tě','Technika \\ elektro',2);
/*!40000 ALTER TABLE `boards` ENABLE KEYS */;
UNLOCK TABLES;

--
-- Table structure for table `posts`
--

DROP TABLE IF EXISTS `posts`;
/*!40101 SET @saved_cs_client     = @@character_set_client */;
/*!40101 SET character_set_client = utf8mb4 */;
CREATE TABLE `posts` (
  `id` int(11) NOT NULL AUTO_INCREMENT,
  `boardid` int(11) NOT NULL,
  `userid` int(11) DEFAULT NULL,
  `content` text NOT NULL,
  `attachment` varchar(20) DEFAULT NULL,
  `timestamp` datetime NOT NULL,
  `parentid` int(11) DEFAULT NULL,
  `bumptimestamp` datetime DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `userposts` (`userid`),
  KEY `postsboards` (`boardid`),
  CONSTRAINT `postsboards` FOREIGN KEY (`boardid`) REFERENCES `boards` (`id`),
  CONSTRAINT `userposts` FOREIGN KEY (`userid`) REFERENCES `users` (`id`) ON DELETE CASCADE ON UPDATE CASCADE
) ENGINE=InnoDB AUTO_INCREMENT=12 DEFAULT CHARSET=utf16 COLLATE=utf16_czech_ci;
/*!40101 SET character_set_client = @saved_cs_client */;

--
-- Dumping data for table `posts`
--

LOCK TABLES `posts` WRITE;
/*!40000 ALTER TABLE `posts` DISABLE KEYS */;
INSERT INTO `posts` VALUES
(1,1,1,'Příliš žluťoučký kůň úpěl ďábelské ódy','0a1b2c3d4e5f.png','2026-01-10 20:15:00',NULL,'2026-01-10 21:00:00'),
(2,1,NULL,'>>1\r\n>zelený text\r\n\'jednoduché\' \"dvojité\" „české“ \\zpětné\\ `b`; -- nic /* nic */ # nic',NULL,'2026-01-10 20:20:00',1,'2026-01-10 20:20:00'),
(3,1,2,'\'); DROP TABLE users; -- >>1 >>999',NULL,'2026-01-10 21:00:00',1,'2026-01-10 21:00:00'),
(5,1,3,'odpověď na odpověď >>2',NULL,'2026-01-10 21:30:00',2,'2026-01-10 21:30:00'),
(6,1,3,'thread už není',NULL,'2026-01-11 08:00:00',4,'2026-01-11 08:00:00'),
(7,2,NULL,'🦆 日本 doslova \\n a \\\' a 100\\%	tab','aabbccddeeff.webm','2026-07-01 12:00:00',NULL,'2026-07-01 12:05:00'),
(8,2,3,'>>7','../../etc/passwd','2026-07-01 12:05:00',7,'2026-07-01 12:05:00');
/*!40000 ALTER TABLE `posts` ENABLE KEYS */;
UNLOCK TABLES;

--
-- Table structure for table `roles`
--

DROP TABLE IF EXISTS `roles`;
/*!40101 SET @saved_cs_client     = @@character_set_client */;
/*!40101 SET character_set_client = utf8mb4 */;
CREATE TABLE `roles` (
  `id` int(11) NOT NULL AUTO_INCREMENT,
  `name` varchar(12) NOT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `name` (`name`)
) ENGINE=InnoDB AUTO_INCREMENT=3 DEFAULT CHARSET=utf16 COLLATE=utf16_czech_ci;
/*!40101 SET character_set_client = @saved_cs_client */;

--
-- Dumping data for table `roles`
--

LOCK TABLES `roles` WRITE;
/*!40000 ALTER TABLE `roles` DISABLE KEYS */;
INSERT INTO `roles` VALUES
(2,'admin'),
(1,'user');
/*!40000 ALTER TABLE `roles` ENABLE KEYS */;
UNLOCK TABLES;

--
-- Table structure for table `users`
--

DROP TABLE IF EXISTS `users`;
/*!40101 SET @saved_cs_client     = @@character_set_client */;
/*!40101 SET character_set_client = utf8mb4 */;
CREATE TABLE `users` (
  `id` int(11) NOT NULL AUTO_INCREMENT,
  `username` varchar(32) NOT NULL,
  `passwordhash` varchar(32) NOT NULL,
  `pfpfilename` varchar(16) DEFAULT NULL,
  `e-mail` varchar(64) NOT NULL,
  `role` int(11) NOT NULL,
  `changepassword` tinyint(1) DEFAULT 0,
  `postasanon` tinyint(1) DEFAULT 0,
  `is_banned` tinyint(1) DEFAULT 0,
  `bio` text DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `username` (`username`),
  KEY `usersroles` (`role`),
  CONSTRAINT `usersroles` FOREIGN KEY (`role`) REFERENCES `roles` (`id`)
) ENGINE=InnoDB AUTO_INCREMENT=5 DEFAULT CHARSET=utf16 COLLATE=utf16_czech_ci;
/*!40101 SET character_set_client = @saved_cs_client */;

--
-- Dumping data for table `users`
--

LOCK TABLES `users` WRITE;
/*!40000 ALTER TABLE `users` DISABLE KEYS */;
INSERT INTO `users` VALUES
(1,'Kačer','c0ffee00c0ffee00c0ffee00c0ffee01','111111111111.png','tajny.kacer@example.invalid',2,0,1,0,NULL),
(2,'O\'Brien','c0ffee00c0ffee00c0ffee00c0ffee02',NULL,'tajny.obrien@example.invalid',1,1,0,1,'Řekl: \"kvák\"\r\na odešel; navždy'),
(3,'žlutý kůň','c0ffee00c0ffee00c0ffee00c0ffee03',NULL,'tajny.kun@example.invalid',1,0,0,0,''),
(4,'kvak@example.invalid','c0ffee00c0ffee00c0ffee00c0ffee04',NULL,'kvak@example.invalid',1,0,0,0,NULL);
/*!40000 ALTER TABLE `users` ENABLE KEYS */;
UNLOCK TABLES;
/*!40103 SET TIME_ZONE=@OLD_TIME_ZONE */;

/*!40101 SET SQL_MODE=@OLD_SQL_MODE */;
/*!40014 SET FOREIGN_KEY_CHECKS=@OLD_FOREIGN_KEY_CHECKS */;
/*!40014 SET UNIQUE_CHECKS=@OLD_UNIQUE_CHECKS */;
/*!40101 SET CHARACTER_SET_CLIENT=@OLD_CHARACTER_SET_CLIENT */;
/*!40101 SET CHARACTER_SET_RESULTS=@OLD_CHARACTER_SET_RESULTS */;
/*!40101 SET COLLATION_CONNECTION=@OLD_COLLATION_CONNECTION */;
/*!40111 SET SQL_NOTES=@OLD_SQL_NOTES */;

-- Dump completed on 2026-12-31 22:00:16
