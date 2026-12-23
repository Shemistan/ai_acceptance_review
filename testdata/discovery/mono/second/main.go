package main

func main() {
	router.GET("/items", show)
	router.HandleFunc("/other", other).Methods("POST")
}
