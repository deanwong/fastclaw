package main

import (
	"log"
	"time"
)

func logProcessor() {
	for {
		log.Println("logProcessor: running")
		time.Sleep(1 * time.Second)
	}
}

func userRequestHandler() {
	for {
		log.Println("userRequestHandler: running")
		time.Sleep(1 * time.Second)
	}
}

func main() {
	go logProcessor()
	go userRequestHandler()

	// 保持主协程运行
	select {}
}
