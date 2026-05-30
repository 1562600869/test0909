package main

import (
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

type Student struct {
	ID       int    `json:"id"`
	Nickname string `json:"nickname"`
	Game     string `json:"game"`
	Rank     string `json:"rank"`
}

type TrainingRecord struct {
	ID           int     `json:"id"`
	StudentID    int     `json:"student_id"`
	StudentName  string  `json:"student_name,omitempty"`
	Date         string  `json:"date"`
	TrainingType string  `json:"training_type"`
	Duration     float64 `json:"duration"`
}

type RankRecord struct {
	ID          int    `json:"id"`
	StudentID   int    `json:"student_id"`
	StudentName string `json:"student_name,omitempty"`
	NewRank     string `json:"new_rank"`
	UpdateTime  string `json:"update_time"`
	Date        string `json:"date"`
}

type MonthlyRanking struct {
	StudentID   int     `json:"student_id"`
	StudentName string  `json:"student_name"`
	Game        string  `json:"game"`
	TotalHours  float64 `json:"total_hours"`
}

var (
	db           *sql.DB
	validGames   = map[string]bool{"LOL": true, "DOTA2": true, "CS2": true, "Valorant": true, "王者荣耀": true}
	validTrainingTypes = map[string]bool{"对局": true, "录像分析": true, "基本功练习": true, "团队配合": true}
)

func isValidGame(game string) bool {
	return validGames[game]
}

func isValidTrainingType(t string) bool {
	return validTrainingTypes[t]
}

func initDB() {
	var err error
	db, err = sql.Open("sqlite3", "./esports_training.db")
	if err != nil {
		log.Fatal(err)
	}

	migrateSQL := `
	CREATE TABLE IF NOT EXISTS students (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		nickname TEXT NOT NULL UNIQUE,
		game TEXT NOT NULL,
		current_rank TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS training_records (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		student_id INTEGER NOT NULL,
		date TEXT NOT NULL,
		training_type TEXT NOT NULL,
		duration REAL NOT NULL,
		FOREIGN KEY (student_id) REFERENCES students(id)
	);

	CREATE TABLE IF NOT EXISTS rank_records_new (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		student_id INTEGER NOT NULL,
		new_rank TEXT NOT NULL,
		update_time TEXT NOT NULL,
		date TEXT NOT NULL,
		FOREIGN KEY (student_id) REFERENCES students(id),
		UNIQUE(student_id, date)
	);
	`
	_, err = db.Exec(migrateSQL)
	if err != nil {
		log.Fatal(err)
	}

	_, err = db.Exec(`
		INSERT OR IGNORE INTO rank_records_new (id, student_id, new_rank, update_time, date)
		SELECT id, student_id, new_rank, update_time, substr(update_time, 1, 10) as date
		FROM rank_records
	`)
	if err != nil {
		log.Println("Warning: data migration issue:", err)
	}

	_, err = db.Exec("DROP TABLE IF EXISTS rank_records")
	if err != nil {
		log.Println("Warning: drop table issue:", err)
	}

	_, err = db.Exec("ALTER TABLE rank_records_new RENAME TO rank_records")
	if err != nil {
		log.Println("Warning: rename table issue:", err)
	}
}

func enableCORS(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
}

func handleStudents(w http.ResponseWriter, r *http.Request) {
	enableCORS(w)
	w.Header().Set("Content-Type", "application/json")

	switch r.Method {
	case "OPTIONS":
		w.WriteHeader(http.StatusOK)
		return
	case "GET":
		rows, err := db.Query("SELECT id, nickname, game, current_rank FROM students ORDER BY id DESC")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		defer rows.Close()

		students := []Student{}
		for rows.Next() {
			var s Student
			err := rows.Scan(&s.ID, &s.Nickname, &s.Game, &s.Rank)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			students = append(students, s)
		}
		json.NewEncoder(w).Encode(students)

	case "POST":
		var s Student
		err := json.NewDecoder(r.Body).Decode(&s)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		if !isValidGame(s.Game) {
			http.Error(w, "无效的游戏类型，只能是: LOL, DOTA2, CS2, Valorant, 王者荣耀", http.StatusBadRequest)
			return
		}

		result, err := db.Exec("INSERT INTO students (nickname, game, current_rank) VALUES (?, ?, ?)",
			s.Nickname, s.Game, s.Rank)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		id, _ := result.LastInsertId()
		s.ID = int(id)

		now := time.Now()
		_, err = db.Exec("INSERT INTO rank_records (student_id, new_rank, update_time, date) VALUES (?, ?, ?, ?)",
			id, s.Rank, now.Format("2006-01-02 15:04:05"), now.Format("2006-01-02"))
		if err != nil {
			log.Println("Warning: failed to insert initial rank record:", err)
		}

		json.NewEncoder(w).Encode(s)

	case "PUT":
		var s Student
		err := json.NewDecoder(r.Body).Decode(&s)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		if !isValidGame(s.Game) {
			http.Error(w, "无效的游戏类型，只能是: LOL, DOTA2, CS2, Valorant, 王者荣耀", http.StatusBadRequest)
			return
		}

		var oldRank string
		err = db.QueryRow("SELECT current_rank FROM students WHERE id = ?", s.ID).Scan(&oldRank)
		if err != nil {
			http.Error(w, "Student not found", http.StatusNotFound)
			return
		}

		_, err = db.Exec("UPDATE students SET nickname = ?, game = ?, current_rank = ? WHERE id = ?",
			s.Nickname, s.Game, s.Rank, s.ID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		if oldRank != s.Rank {
			now := time.Now()
			_, err = db.Exec("INSERT INTO rank_records (student_id, new_rank, update_time, date) VALUES (?, ?, ?, ?)",
				s.ID, s.Rank, now.Format("2006-01-02 15:04:05"), now.Format("2006-01-02"))
			if err != nil {
				log.Println("Warning: failed to insert rank record (可能同一天已更新过段位):", err)
			}
		}

		json.NewEncoder(w).Encode(s)

	case "DELETE":
		idStr := r.URL.Query().Get("id")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			http.Error(w, "Invalid ID", http.StatusBadRequest)
			return
		}

		_, err = db.Exec("DELETE FROM training_records WHERE student_id = ?", id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		_, err = db.Exec("DELETE FROM rank_records WHERE student_id = ?", id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		_, err = db.Exec("DELETE FROM students WHERE id = ?", id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		json.NewEncoder(w).Encode(map[string]string{"status": "success"})
	}
}

func handleTrainingRecords(w http.ResponseWriter, r *http.Request) {
	enableCORS(w)
	w.Header().Set("Content-Type", "application/json")

	switch r.Method {
	case "OPTIONS":
		w.WriteHeader(http.StatusOK)
		return
	case "GET":
		studentID := r.URL.Query().Get("student_id")
		query := `
			SELECT tr.id, tr.student_id, s.nickname, tr.date, tr.training_type, tr.duration 
			FROM training_records tr 
			JOIN students s ON tr.student_id = s.id 
		`
		var args []interface{}
		if studentID != "" {
			query += " WHERE tr.student_id = ?"
			args = append(args, studentID)
		}
		query += " ORDER BY tr.date DESC, tr.id DESC"

		rows, err := db.Query(query, args...)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		defer rows.Close()

		records := []TrainingRecord{}
		for rows.Next() {
			var tr TrainingRecord
			err := rows.Scan(&tr.ID, &tr.StudentID, &tr.StudentName, &tr.Date, &tr.TrainingType, &tr.Duration)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			records = append(records, tr)
		}
		json.NewEncoder(w).Encode(records)

	case "POST":
		var tr TrainingRecord
		err := json.NewDecoder(r.Body).Decode(&tr)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		if !isValidTrainingType(tr.TrainingType) {
			http.Error(w, "无效的训练类型，只能是: 对局, 录像分析, 基本功练习, 团队配合", http.StatusBadRequest)
			return
		}

		if tr.Duration <= 0 {
			http.Error(w, "训练时长必须为正数", http.StatusBadRequest)
			return
		}

		result, err := db.Exec("INSERT INTO training_records (student_id, date, training_type, duration) VALUES (?, ?, ?, ?)",
			tr.StudentID, tr.Date, tr.TrainingType, tr.Duration)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		id, _ := result.LastInsertId()
		tr.ID = int(id)
		json.NewEncoder(w).Encode(tr)

	case "DELETE":
		idStr := r.URL.Query().Get("id")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			http.Error(w, "Invalid ID", http.StatusBadRequest)
			return
		}

		_, err = db.Exec("DELETE FROM training_records WHERE id = ?", id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		json.NewEncoder(w).Encode(map[string]string{"status": "success"})
	}
}

func handleRankRecords(w http.ResponseWriter, r *http.Request) {
	enableCORS(w)
	w.Header().Set("Content-Type", "application/json")

	if r.Method == "OPTIONS" {
		w.WriteHeader(http.StatusOK)
		return
	}

	studentID := r.URL.Query().Get("student_id")
	if studentID == "" {
		http.Error(w, "student_id is required", http.StatusBadRequest)
		return
	}

	rows, err := db.Query(`
		SELECT rr.id, rr.student_id, s.nickname, rr.new_rank, rr.update_time, rr.date 
		FROM rank_records rr 
		JOIN students s ON rr.student_id = s.id 
		WHERE rr.student_id = ? 
		ORDER BY rr.update_time DESC
	`, studentID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	records := []RankRecord{}
	for rows.Next() {
		var rr RankRecord
		err := rows.Scan(&rr.ID, &rr.StudentID, &rr.StudentName, &rr.NewRank, &rr.UpdateTime, &rr.Date)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		records = append(records, rr)
	}
	json.NewEncoder(w).Encode(records)
}

func handleMonthlyRanking(w http.ResponseWriter, r *http.Request) {
	enableCORS(w)
	w.Header().Set("Content-Type", "application/json")

	if r.Method == "OPTIONS" {
		w.WriteHeader(http.StatusOK)
		return
	}

	now := time.Now()
	year, month, _ := now.Date()
	startDate := fmt.Sprintf("%04d-%02d-01", year, month)
	endDate := fmt.Sprintf("%04d-%02d-31", year, month)

	rows, err := db.Query(`
		SELECT s.id, s.nickname, s.game, COALESCE(SUM(tr.duration), 0) as total_hours
		FROM students s
		LEFT JOIN training_records tr ON s.id = tr.student_id 
			AND tr.date >= ? AND tr.date <= ?
		GROUP BY s.id, s.nickname, s.game
		ORDER BY total_hours DESC
		LIMIT 10
	`, startDate, endDate)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	rankings := []MonthlyRanking{}
	for rows.Next() {
		var mr MonthlyRanking
		err := rows.Scan(&mr.StudentID, &mr.StudentName, &mr.Game, &mr.TotalHours)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		rankings = append(rankings, mr)
	}
	json.NewEncoder(w).Encode(rankings)
}

func main() {
	port := flag.String("port", "4800", "Server port")
	flag.Parse()

	initDB()
	defer db.Close()

	http.HandleFunc("/api/students", handleStudents)
	http.HandleFunc("/api/training", handleTrainingRecords)
	http.HandleFunc("/api/rank-history", handleRankRecords)
	http.HandleFunc("/api/monthly-ranking", handleMonthlyRanking)

	fs := http.FileServer(http.Dir("./static"))
	http.Handle("/", fs)

	fmt.Printf("Server starting on port %s...\n", *port)
	log.Fatal(http.ListenAndServe(":"+*port, nil))
}
