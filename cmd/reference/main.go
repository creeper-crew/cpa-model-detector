// Offline reference activation. It does not open the history database or call a model.
package main

import (
 "context"
 "encoding/json"
 "flag"
 "log"
 "os"
 "time"

 "cpa-model-detector/internal/scoring"
)

func main(){
 root:=flag.String("library-dir","","existing model-detector library directory")
 bank:=flag.String("bank-dir","","verified offline reference directory")
 flag.Parse()
 if *root==""||*bank==""{log.Fatal("--library-dir and --bank-dir are required")}
 ctx,cancel:=context.WithTimeout(context.Background(),time.Minute);defer cancel()
 info,err:=scoring.New(*root,nil).Import(ctx,*bank)
 if err!=nil{log.Fatal(err)}
 _=json.NewEncoder(os.Stdout).Encode(info)
}
