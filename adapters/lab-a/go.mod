module github.com/Helixzhang/pgd1/adapters/lab-a

go 1.27.3

require (
	cnb.cool/114514n/D1Driver v0.4.0
	github.com/Helixzhang/pgd1/harness v0.0.0
	gorm.io/gorm v1.31.2
)

require (
	github.com/jinzhu/inflection v1.0.0 // indirect
	github.com/jinzhu/now v1.1.5 // indirect
	golang.org/x/text v0.43.0 // indirect
)

replace github.com/Helixzhang/pgd1/harness => ../../harness
